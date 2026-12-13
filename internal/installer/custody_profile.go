package installer

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/clientcert"
)

func (c *ConfigDir) profile() (Profile, error) {
	b, err := c.read("installation.json")
	if err != nil {
		return Profile{}, err
	}
	var p Profile
	if err = json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if p.PreviousAdminKey != "" && (!p.BootstrapPending || filepath.Dir(p.PreviousAdminKey) != c.path) {
		return p, problem("custody", nil)
	}
	if p.answersOnly() {
		return p, nil
	}
	for _, file := range []string{p.AdminKey, p.AdminCert, p.KnownHosts} {
		if filepath.Dir(file) != c.path {
			return p, problem("custody", nil)
		}
	}
	return p, nil
}
func (e *Engine) saveProfile(ctx context.Context, p *Plan, i Identities, a admin) (Profile, error) {
	profile, err := e.profileForPlan(p)
	if err != nil {
		return Profile{}, err
	}
	c := e.Credentials
	cert, err := clientcert.ParseCertificate(i.CA.Data["tls.crt"])
	if err != nil {
		return Profile{}, err
	}
	profile.CAPin = clientcert.Pin(cert)
	profile, host := c.profileEndpoint(profile, p.choices, i.Host.Data["public"])
	caName := "ca-" + publicDigest(i.CA.Data["tls.crt"]) + ".crt"
	// A pending handoff keeps its staged key; completed applies rotate it.
	keyName, certName := "admin-"+publicDigest(a.public)+".key", "admin-"+a.id+".crt"
	// Replace whole so interrupted writes never publish a partial private key.
	if err = c.replace(keyName, "admin-"+a.id+".key.tmp", a.key); err != nil {
		return Profile{}, err
	}
	for name, data := range map[string][]byte{
		certName: a.cert, caName: i.CA.Data["tls.crt"], filepath.Base(profile.KnownHosts): host,
	} {
		if err = c.save(name, data); err != nil {
			return Profile{}, err
		}
	}
	profile.BackupRecipient, err = e.backupKey()
	if err != nil {
		return Profile{}, err
	}
	signing, err := e.ensureBackupSigning(ctx, p.choices.Namespace, profile.BackupRecipient)
	if err != nil {
		return Profile{}, err
	}
	defer clear(signing)
	profile.BackupPublicKey = base64.StdEncoding.EncodeToString(signing[32:])
	profile.AdminKey, profile.AdminCert = c.pathFor(keyName), c.pathFor(certName)
	profile.CAFile = c.pathFor(caName)
	profile.BackupKey = c.pathFor("backup.agekey")
	if err = c.saveProfile(profile, a.id); err != nil {
		return Profile{}, err
	}
	return profile, e.saveBackupJob(ctx, p, profile)
}
func (e *Engine) profileForPlan(p *Plan) (Profile, error) {
	profile := Profile{
		Identity: "admin", Version: 1, ServerVersion: p.release.Version(), Context: p.choices.Context,
		ClusterUID:        p.uid,
		BootstrapPending:  true,
		Ready:             p.previous.Ready,
		Namespace:         p.choices.Namespace,
		PipelineNamespace: p.choices.PipelineNamespace,
	}
	profile.PreviousAdminKey = p.previous.AdminKey
	if p.previous.BootstrapPending {
		profile.PreviousAdminKey = p.previous.PreviousAdminKey
	}
	v, err := inputs(p.release.chart, p.request.Values, p.choices.Namespace)
	if err != nil {
		return Profile{}, err
	}
	if settingText(v, "secretStore", "bundled") == "on" {
		profile.RecoveryKey = e.Credentials.pathFor("recovery")
	}
	return profile, nil
}

func (c *ConfigDir) profileEndpoint(profile Profile, choices Choices, hostKey []byte) (Profile, []byte) {
	profile.ServerURL, profile.MCPURL = choices.URL, choices.URL+"/mcp"
	profile.HTTPSServicePort = choices.HTTPSServicePort
	profile.HTTPSNodePort, profile.SSHNodePort = choices.HTTPSNodePort, choices.SSHNodePort
	u, _ := url.Parse(choices.URL)
	profile.SSHURL = "ssh://git@" + net.JoinHostPort(u.Hostname(), strconv.Itoa(choices.SSHPort))
	host := []byte("[" + u.Hostname() + "]:" + strconv.Itoa(choices.SSHPort) + " " + string(hostKey))
	profile.KnownHosts = c.pathFor("known_hosts-" + publicDigest(host))
	return profile, host
}

func publicDigest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// prune removes every earlier credential file of this profile except those the
// Git helper still names, including copies an earlier failed repair kept.
func (c *ConfigDir) prune(current Profile, helper []string) error {
	earlier, err := EarlierCredentials(current)
	if err != nil {
		return problem("custody", err)
	}
	for _, path := range earlier {
		if slices.Contains(helper, path) {
			continue
		}
		if err := c.root.Remove(filepath.Base(path)); err != nil && !isAbsent(err) {
			return err
		}
	}
	return c.directory.Sync()
}

// credentialName matches the digest-named files saveProfile writes.
func credentialName(name string) bool {
	for _, shape := range [][2]string{{"admin-", ".key"}, {"admin-", ".key.tmp"}, {"admin-", ".crt"}, {"ca-", ".crt"}, {"known_hosts-", ""}} {
		digest, ok := strings.CutPrefix(name, shape[0])
		digest, cut := strings.CutSuffix(digest, shape[1])
		if ok && cut && len(digest) == 64 && strings.Trim(digest, "0123456789abcdef") == "" {
			return true
		}
	}
	return false
}

// EarlierCredentials lists the administrator, CA and host-key files in the
// profile's directory that the profile no longer names.
func EarlierCredentials(p Profile) ([]string, error) {
	dir := filepath.Dir(p.AdminKey)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	current := []string{p.AdminKey, p.AdminCert, p.CAFile, p.KnownHosts}
	var earlier []string
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.Type().IsRegular() && credentialName(entry.Name()) && !slices.Contains(current, path) {
			earlier = append(earlier, path)
		}
	}
	return earlier, nil
}
