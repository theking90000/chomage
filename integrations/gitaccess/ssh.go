// Package gitaccess selects a single local identity per Git role. Commands
// using a deploy key ignore credential helpers and user SSH configuration.
package gitaccess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func Environment(from []string) []string {
	var env []string
	for _, entry := range from {
		k, _, _ := strings.Cut(entry, "=")
		if k == "CHOMAGE_PASSPHRASE" || k == "CHOMAGE_PASSPHRASE_FD" {
			continue
		}
		if strings.HasPrefix(k, "GIT_") {
			switch k {
			case "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM":
			default:
				continue
			}
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1")
}

func readerSocket(dir string) string { return filepath.Join(dir, "reader-%C") }

// Git interprets GIT_SSH_COMMAND with a shell. Reject any path that could
// expand in the shell or in an OpenSSH option parser.
func pinned(dir, role string, reuseReader, useAgent bool) ([]string, error) {
	if role != "git-reader" && role != "git-bootstrap" && role != "git-writer" {
		return nil, errors.New("invalid Git credential role")
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsAny(dir, "'\n\r\t\"\\$%*?`") {
		return nil, errors.New("expected an absolute, stable SSH profile directory")
	}
	key := filepath.Join(dir, role)
	socket := "none"
	if useAgent {
		key += ".pub"
		socket = "'" + filepath.Join(dir, "sign") + "'"
	}
	hosts := filepath.Join(dir, "known_hosts")
	command := "ssh -F /dev/null -o BatchMode=yes -o PasswordAuthentication=no -o PreferredAuthentications=publickey -o IdentitiesOnly=yes -o IdentityAgent=" + socket + " -o StrictHostKeyChecking=yes -o GlobalKnownHostsFile=/dev/null -o UpdateHostKeys=no -o HostKeyAlgorithms=ssh-ed25519 -o ConnectTimeout=12 -o 'UserKnownHostsFile=\"" + hosts + "\"' -i '" + key + "'"
	if reuseReader && role == "git-reader" {
		command += " -o ControlMaster=auto -o ControlPersist=10s -S '" + readerSocket(dir) + "'"
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=" + os.Getenv("HOME"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	env = Environment(env)
	return append(env, "GIT_SSH_COMMAND="+command, "GIT_SSH_VARIANT=ssh", "GIT_ALLOW_PROTOCOL=ssh"), nil
}
