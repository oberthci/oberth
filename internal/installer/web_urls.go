package installer

import "github.com/oberthci/oberth/internal/apicontract"

func validateWebURLs(addresses []string) error {
	for _, address := range addresses {
		u, err := apicontract.ParseWebOrigin(address)
		if err != nil {
			return problem("web-url", err)
		}
		if !apicontract.ASCIIHost(u.Hostname()) {
			ascii, err := apicontract.PunycodeAddress(u)
			if err != nil {
				return described("web-url", err, "Host has no valid punycode form.")
			}
			return described("web-url-host", nil, "--web-url "+ascii)
		}
	}
	return nil
}
