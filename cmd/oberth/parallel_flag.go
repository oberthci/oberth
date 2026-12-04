package main

import "strconv"

// A numeric choice retains its exact native meaning; auto clears that choice.
type parallelFlag struct {
	value string
}

func (f *parallelFlag) String() string { return f.value }

func (f *parallelFlag) Set(value string) error {
	if value != "auto" {
		if _, err := strconv.Atoi(value); err != nil {
			return err
		}
	}
	f.value = value
	return nil
}
