package fake

import (
	"crypto/subtle"
	"encoding/base64"
	"slices"
)

func (s *Store) generation(method, path string, data map[string]any) (int, any) {
	const token = "temporary-generated-rootxx"
	if s.Sealed {
		return 503, map[string]any{"errors": []string{"Vault is sealed"}}
	}
	if method == "GET" {
		return 200, map[string]any{"required": 1, "otp_length": len(token), "started": s.otp != ""}
	}
	if method != "PUT" {
		return 400, nil
	}
	if path == "/sys/generate-root/attempt" {
		s.otp, _ = data["otp"].(string)
		return 200, map[string]any{"nonce": "writer-upgrade-fixture", "required": 1}
	}
	if data["key"] != "private-share" || data["nonce"] != "writer-upgrade-fixture" || len(s.otp) != len(token) {
		return 400, map[string]any{"errors": []string{"root generation aborted: invalid share"}}
	}
	encoded := make([]byte, len(token))
	subtle.XORBytes(encoded, []byte(token), []byte(s.otp))
	s.otp = ""
	s.Revoked = false
	s.IssuedToken = token
	s.RevokedTokens = slices.DeleteFunc(s.RevokedTokens, func(revoked string) bool { return revoked == token })
	return 200, map[string]any{"nonce": "writer-upgrade-fixture", "complete": true, "encoded_token": base64.RawStdEncoding.EncodeToString(encoded)}
}
