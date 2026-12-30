//go:build !linux

package main

import "errors"

func prepare(string, string, string) error { return errors.New("directory preparation requires Linux") }
