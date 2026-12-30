// Package config defines repository inputs shared by the wizard and worker.
package config

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

func ValidEndpoint(s string) bool {
	u, err := url.Parse(strings.TrimPrefix(s, "s3:"))
	return strings.HasPrefix(s, "s3:https://") && utf8.RuneCountInString(s) <= 2048 &&
		!strings.ContainsAny(s, " ?#") && err == nil && u.Hostname() != "" && u.User == nil &&
		strings.Trim(u.Path, "/") != ""
}

// Only these fields may be passed to Restic as environment variables.
func CredentialKeys() []string {
	return []string{"RESTIC_PASSWORD", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_DEFAULT_REGION"}
}

func Optional(key string) bool {
	return key == "AWS_SESSION_TOKEN" || key == "AWS_DEFAULT_REGION"
}
