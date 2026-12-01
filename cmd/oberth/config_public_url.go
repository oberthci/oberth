package main

import (
	"fmt"
	"net/url"

	"github.com/oberthci/oberth/internal/apicontract"
)

func publicURLHost(key, address string) error {
	u, _ := url.Parse(address)
	if apicontract.ASCIIHost(u.Hostname()) {
		return nil
	}
	ascii, err := apicontract.PunycodeAddress(u)
	if err != nil {
		return serverProblem("config", key+": host has no valid punycode form", nil)
	}
	problem := serverProblem("public-host", key+": host must use ASCII", nil)
	problem.Context = []string{key + ": " + ascii}
	return problem
}

func webURLs(addresses []string) error {
	for i, address := range addresses {
		key := fmt.Sprintf("public.web_urls[%d]", i)
		if _, err := apicontract.ParseWebOrigin(address); err != nil {
			return serverProblem("web-url", key+": expected HTTPS origin", err)
		}
		if err := publicURLHost(key, address); err != nil {
			return err
		}
	}
	return nil
}
