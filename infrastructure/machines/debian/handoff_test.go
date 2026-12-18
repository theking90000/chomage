package debian

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"golang.org/x/crypto/ssh"
)

// This SSH peer interprets a tiny test protocol. It never executes a command.
type trace struct {
	commands                   []string
	header, contents, decision string
	user                       string
}

func (tr *trace) accept(channels <-chan ssh.NewChannel) ssh.Channel {
	open, ok := <-channels
	if !ok || open.ChannelType() != "session" {
		return nil
	}
	ch, reqs, err := open.Accept()
	if err != nil {
		return nil
	}
	req, ok := <-reqs
	var msg struct{ Command string }
	if !ok || req.Type != "exec" || ssh.Unmarshal(req.Payload, &msg) != nil || req.Reply(true, nil) != nil {
		return nil
	}
	tr.commands = append(tr.commands, msg.Command)
	return ch
}

func finish(ch ssh.Channel) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
	ch.Close()
}

func (tr *trace) probe(channels <-chan ssh.NewChannel, v sections) bool {
	ch := tr.accept(channels)
	if ch == nil {
		return false
	}
	in, err := io.ReadAll(io.LimitReader(ch, int64(len(script)+1)))
	if err != nil || !bytes.Equal(in, script) {
		return false
	}
	_, err = ch.Write(envelope(v))
	finish(ch)
	return err == nil
}

const fakeKernel = "fake-kernel\x00\n"
const fakeInitrd = "fake-initrd\xff\x00"
const fakeTail = "\x00DO-NOT-PRINT\xff\n"

func testRelease() artifacts.Release {
	a := func(s string) artifacts.Asset {
		return artifacts.Asset{Size: int64(len(s)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(s)))}
	}
	return artifacts.Release{Version: artifacts.Version, Arch: "amd64", Kernel: a(fakeKernel), Initramfs: a(fakeInitrd)}
}

func TestHandoffRejectsDifferentAssetOrArgumentsBeforeDial(t *testing.T) {
	host, key := syntheticKey(t)
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	f, err := parse(req.Target, envelope(bootSample(false)))
	if err != nil {
		t.Fatal(err)
	}
	req, err = req.Pin(f)
	if err != nil {
		t.Fatal(err)
	}
	req.VerifyReservation = func(context.Context) error { t.Fatal("consumed invalid request"); return nil }
	deny := func(context.Context, string) (net.Conn, error) {
		t.Fatal("contacted a host with mismatched assets or arguments")
		return nil, nil
	}
	for name, modify := range map[string]func(*RAMBootRequest, *artifacts.Release){
		"kernel":           func(_ *RAMBootRequest, r *artifacts.Release) { r.Kernel.SHA256 = r.Initramfs.SHA256 },
		"initramfs":        func(_ *RAMBootRequest, r *artifacts.Release) { r.Initramfs.Size++ },
		"architecture":     func(_ *RAMBootRequest, r *artifacts.Release) { r.Arch = "arm64" },
		"version":          func(_ *RAMBootRequest, r *artifacts.Release) { r.Version = "latest" },
		"installer":        func(_ *RAMBootRequest, r *artifacts.Release) { r.Installer = r.InstallerIndex },
		"kernel arguments": func(r *RAMBootRequest, _ *artifacts.Release) { r.pins.args += " root=/dev/vda" },
		"admin":            func(r *RAMBootRequest, _ *artifacts.Release) { r.AdminIPv4 = netip.MustParsePrefix("198.51.100.41/32") },
		"boot":             func(r *RAMBootRequest, _ *artifacts.Release) { r.ExpectedBootID = uuid },
	} {
		t.Run(name, func(t *testing.T) {
			candidate, pins := req, *req.pins
			candidate.pins = &pins
			release := pins.release
			modify(&candidate, &release)
			if err := startRAM(t.Context(), candidate, key, deny, release, nil, nil, []byte(fakeTail)); !errors.Is(err, ErrInvalidTarget) {
				t.Fatal("accepted inconsistent handoff", err)
			}
		})
	}
	for _, tail := range [][]byte{nil, make([]byte, maxExtension+1)} {
		if err := startRAM(t.Context(), req, key, deny, req.pins.release, nil, nil, tail); !errors.Is(err, ErrStaging) {
			t.Fatal("accepted invalid extension size", err)
		}
	}
	req.pins.release.Initramfs.Size = maxPayload - req.pins.release.Kernel.Size - int64(len(fakeTail))
	if err := startRAM(t.Context(), req, key, deny, req.pins.release, nil, nil, []byte(fakeTail)); !errors.Is(err, ErrStaging) {
		t.Fatal("accepted oversized combined payload", err)
	}
}

func simulate(raw net.Conn, host, client ssh.Signer, scenario string, cancel context.CancelFunc) (tr trace) {
	defer raw.Close()
	cfg := ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		tr.user = meta.User()
		if !bytes.Equal(key.Marshal(), client.PublicKey().Marshal()) {
			return nil, ErrAuthentication
		}
		return nil, nil
	}}
	cfg.AddHostKey(host)
	c, channels, reqs, err := ssh.NewServerConn(raw, &cfg)
	if err != nil {
		return
	}
	defer c.Close()
	go ssh.DiscardRequests(reqs)
	v := bootSample(false)
	switch scenario {
	case "stale-boot":
		v["boot"] = uuid
	case "admin-drift":
		v["ssh"] = "198.51.100.41 30100 192.0.2.10 22"
	case "busy":
		v["loaded"] = "1"
	case "before-guard":
		v["guard"] = "1:42"
	case "before-pending":
		v["idle"] = "0"
	case "before-link":
		v["links"] = strings.ReplaceAll(v["links"], "eth0", "eth1")
		v["routes4"] = strings.ReplaceAll(v["routes4"], "eth0", "eth1")
	case "before-gateway":
		v["routes4"] = strings.Replace(v["routes4"], "192.0.2.1", "192.0.2.2", 1)
	case "before-prefix":
		v["links"] = strings.Replace(v["links"], "24", "23", 1)
	case "before-layout":
		v["disks"] = strings.ReplaceAll(v["disks"], table, uuid)
	}
	if !tr.probe(channels, v) {
		return
	}
	ch := tr.accept(channels)
	if ch == nil {
		return
	}
	reader := bufio.NewReader(ch)
	for range 5 {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		tr.header += line
	}
	switch scenario {
	case "refusal", "oversized", "helper-identity", "missing-guard-id", "invalid-guard-id":
		reply := map[string]string{"refusal": "prerequisite\n", "oversized": strings.Repeat("DO-NOT-PRINT", 50) + "\n", "helper-identity": "identity\n",
			"missing-guard-id": "ready\n", "invalid-guard-id": "ready clear\n"}[scenario]
		_, _ = io.WriteString(ch, reply)
		b, _ := io.ReadAll(reader)
		tr.contents = string(b)
		return
	}
	if _, err := io.WriteString(ch, "ready 1:42\n"); err != nil {
		return
	}
	b := make([]byte, len(fakeKernel+fakeInitrd+fakeTail))
	n, err := io.ReadFull(reader, b)
	tr.contents = string(b[:n])
	if err != nil {
		return
	}
	assets := testRelease()
	headerDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(tr.header)))
	tailHash := fmt.Sprintf("%x", sha256.Sum256(b[len(fakeKernel+fakeInitrd):]))
	response := "verified " + assets.Kernel.SHA256 + " " + assets.Initramfs.SHA256 + " " + tailHash + " " + headerDigest + "\n"
	switch scenario {
	case "integrity":
		response = "integrity\n"
	case "wrong-digest":
		response = strings.Replace(response, assets.Kernel.SHA256, assets.Initramfs.SHA256, 1)
	case "wrong-tail":
		response = strings.Replace(response, tailHash, assets.Initramfs.SHA256, 1)
	case "missing-tail":
		response = strings.Replace(response, tailHash+" ", "", 1)
	case "wrong-manifest":
		response = strings.Replace(response, headerDigest, strings.Repeat("a", 64), 1)
	case "truncated":
		return
	case "cancel":
		cancel()
		return
	}
	if _, err := io.WriteString(ch, response); err != nil {
		return
	}
	v["memory"] = strings.Replace(v["memory"], "1600000", "1350000", 1)
	v["guard"] = "1:42"
	switch scenario {
	case "lost-guard":
		v["guard"] = "clear"
	case "replaced-guard":
		v["guard"] = "1:43"
	case "pending-during-transfer":
		v["idle"] = "0"
	case "changed-id":
		v["uuid"] = strings.Replace(v["uuid"], "45", "46", 1)
	case "new-boot":
		v["boot"] = uuid
	case "new-source":
		v["ssh"] = "198.51.100.41 30100 192.0.2.10 22"
	case "new-route":
		v["routes4"] = strings.Replace(v["routes4"], "192.0.2.1", "192.0.2.2", 1)
	case "new-link":
		v["links"] = strings.ReplaceAll(v["links"], "eth0", "eth1")
		v["routes4"] = strings.ReplaceAll(v["routes4"], "eth0", "eth1")
	case "new-layout":
		v["disks"] = strings.ReplaceAll(v["disks"], table, uuid)
	case "loaded-during-transfer":
		v["loaded"] = "1"
	case "low-memory":
		v["memory"] = strings.Replace(v["memory"], "1350000", "250000", 1)
	}
	if !tr.probe(channels, v) {
		return
	}
	b, _ = io.ReadAll(io.LimitReader(reader, 80))
	tr.decision = string(b)
	if tr.decision == "" || scenario == "lost-after-dispatch" {
		return
	}
	reply := "queued\n"
	if scenario == "error-after-dispatch" {
		reply = "prerequisite\n"
	}
	if scenario == "extra-after-dispatch" {
		reply += "DO-NOT-PRINT\n"
	}
	_, _ = io.WriteString(ch, reply)
	finish(ch)
	_ = c.Wait()
	return
}

func TestHandoffSSH(t *testing.T) {
	host, _ := syntheticKey(t)
	user, key := syntheticKey(t)
	stale := errors.New("reservation superseded")
	for _, tc := range []struct {
		name     string
		want     error
		channels int
		decision bool
	}{
		{"accepted", nil, 3, true}, {"debian-sudo", nil, 3, true},
		{"stale-boot", ErrIdentity, 1, false}, {"admin-drift", ErrIdentity, 1, false}, {"busy", ErrPrerequisite, 1, false},
		{"before-guard", ErrPrerequisite, 1, false}, {"before-pending", ErrPrerequisite, 1, false},
		{"before-link", ErrIdentity, 1, false}, {"before-gateway", ErrIdentity, 1, false}, {"before-prefix", ErrIdentity, 1, false}, {"before-layout", ErrIdentity, 1, false},
		{"refusal", ErrPrerequisite, 2, false}, {"helper-identity", ErrIdentity, 2, false}, {"oversized", ErrStaging, 2, false},
		{"missing-guard-id", ErrStaging, 2, false}, {"invalid-guard-id", ErrStaging, 2, false},
		{"stale-reservation", stale, 2, false},
		{"integrity", artifacts.ErrIntegrity, 2, false}, {"wrong-digest", ErrStaging, 2, false}, {"truncated", ErrStaging, 2, false},
		{"wrong-tail", ErrStaging, 2, false}, {"missing-tail", ErrStaging, 2, false},
		{"wrong-manifest", ErrStaging, 2, false}, {"new-link", ErrIdentity, 3, false},
		{"cancel", context.Canceled, 2, false}, {"short-kernel", ErrStaging, 2, false}, {"short-initrd", ErrStaging, 2, false},
		{"changed-id", ErrIdentity, 3, false}, {"new-boot", ErrIdentity, 3, false}, {"new-source", ErrIdentity, 3, false},
		{"new-route", ErrIdentity, 3, false}, {"new-layout", ErrIdentity, 3, false},
		{"loaded-during-transfer", ErrPrerequisite, 3, false}, {"low-memory", ErrPrerequisite, 3, false},
		{"pending-during-transfer", ErrPrerequisite, 3, false},
		{"lost-guard", ErrPrerequisite, 3, false}, {"replaced-guard", ErrPrerequisite, 3, false},
		{"lost-after-dispatch", ErrHandoffUnconfirmed, 3, true}, {"error-after-dispatch", ErrHandoffUnconfirmed, 3, true},
		{"extra-after-dispatch", ErrHandoffUnconfirmed, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := bootRequest()
			req.Target.HostKey = hostLine(host)
			wantUser := "root"
			if tc.name == "debian-sudo" {
				wantUser = "debian"
				req.Target.User = wantUser
			}
			observed, err := parse(req.Target, envelope(bootSample(false)))
			if err != nil {
				t.Fatal(err)
			}
			req, err = req.Pin(observed)
			if err != nil {
				t.Fatal(err)
			}
			raw, peer := socketPair(t)
			if err := peer.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
				t.Fatal(err)
			}
			limit, stop := context.WithTimeout(t.Context(), 8*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(limit)
			defer cancel()
			done := make(chan trace, 1)
			go func() { done <- simulate(peer, host, user, tc.name, cancel) }()
			calls := 0
			dial := func(_ context.Context, address string) (net.Conn, error) {
				calls++
				if address != "192.0.2.10:22" || calls != 1 {
					t.Fatal("unexpected SSH dial")
				}
				return raw, nil
			}
			kernel, initrd := fakeKernel, fakeInitrd
			if tc.name == "short-kernel" {
				kernel = "short"
			}
			if tc.name == "short-initrd" {
				initrd = "short"
			}
			r := testRelease()
			// Only the internal simulation receives synthetic image bytes.
			req.pins.release = r
			checked := 0
			req.VerifyReservation = func(context.Context) error {
				checked++
				if tc.want == stale {
					return stale
				}
				return nil
			}
			req.MachineConfig = []byte("DO-NOT-PRINT")
			err = startRAM(ctx, req, key, dial, r, strings.NewReader(kernel), strings.NewReader(initrd), []byte(fakeTail))
			if checked > 1 || (checked == 1) != (tc.channels == 3 || tc.want == stale) {
				t.Fatal("reservation checked at wrong step", checked)
			}
			if !errors.Is(err, tc.want) || errors.Is(err, ErrHandoffUnconfirmed) != (tc.want == ErrHandoffUnconfirmed) ||
				err != nil && strings.Contains(err.Error(), "DO-NOT-PRINT") {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
			select {
			case tr := <-done:
				if tr.user != wantUser || len(tr.commands) != tc.channels || tr.commands[0] != req.Target.command(inspectProgram) ||
					tc.channels == 3 && tr.commands[2] != tr.commands[0] {
					t.Fatalf("unexpected SSH user or number of commands (%d)", len(tr.commands))
				}
				if tc.channels >= 2 {
					if strings.Contains(tr.commands[1], "DO-NOT-PRINT") || strings.Contains(tr.header, "DO-NOT-PRINT") {
						t.Fatal("exposed private config outside the binary transfer")
					}
					if !strings.HasPrefix(tr.commands[1], req.Target.command("/usr/bin/python3 -I -B -S -c ")) ||
						strings.Contains(tr.commands[1], req.ExpectedBootID) || strings.Contains(tr.commands[1], req.Target.Address) {
						t.Fatal("expected a fixed isolated helper")
					}
					args, _ := kernelArgs(req.Target.Arch, req.Target.Link)
					want := fmt.Sprintf("%s 198.51.100.40 192.0.2.10 22 amd64 %s eth0 02:00:00:00:00:10 24 192.0.2.1\n%d %s\n%d %s\n%d %x\n%s\n",
						req.ExpectedBootID, req.Version, r.Kernel.Size, r.Kernel.SHA256, r.Initramfs.Size, r.Initramfs.SHA256, len(fakeTail), sha256.Sum256([]byte(fakeTail)), args)
					if tr.header != want {
						t.Fatal("wrong manifest")
					}
				}
				if tc.channels == 3 && tr.contents != fakeKernel+fakeInitrd+fakeTail {
					t.Fatal("wrong or truncated payload")
				}
				if (tc.name == "refusal" || tc.name == "helper-identity" || tc.name == "oversized" ||
					tc.name == "missing-guard-id" || tc.name == "invalid-guard-id") && tr.contents != "" {
					t.Fatal("sent data before readiness")
				}
				decision := ""
				if tc.decision {
					decision = fmt.Sprintf("handoff %x\n", sha256.Sum256([]byte(tr.header)))
				}
				if tr.decision != decision {
					t.Fatal("unexpected handoff decision")
				}
			case <-limit.Done():
				t.Fatal("SSH test did not terminate")
			}
		})
	}
}
