package apicontract

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ParseWebOrigin accepts an HTTPS origin without wildcards or URL suffixes.
// Callers use ASCIIHost and PunycodeAddress to offer host spelling recovery.
func ParseWebOrigin(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || strings.ContainsAny(address, "*?#") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid browser origin")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("invalid browser origin port")
		}
	}
	return u, nil
}
