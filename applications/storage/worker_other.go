//go:build !linux

package main

import "errors"

func prepare(string, string, bool) error { return errors.New("directory preparation requires Linux") }
