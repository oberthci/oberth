package main

import "strings"

type webURLFlag struct{ urls []string }

func (r installationRequest) webURLs() []string {
	if f := r.flags.Lookup("web-url"); f != nil {
		return f.Value.(*webURLFlag).urls
	}
	return nil
}

func (f *webURLFlag) String() string { return strings.Join(f.urls, ",") }

func (f *webURLFlag) Set(value string) error {
	if value == "" {
		f.urls = []string{}
	} else {
		f.urls = append(f.urls, value)
	}
	return nil
}
