// Command verify checks one Cloudflare zone with a dedicated read-only token.
// It never writes DNS records, calls Kubernetes or enables a writer.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/dns/evidence"
	"github.com/theking90000/chomage/applications/dns/internal/cloudflare"
)

func main() {
	describe := flag.Bool("describe", false, "show derived identities offline")
	source := flag.String("source", "", "check a captured DNSEndpointList as well as the provider")
	flag.Parse()
	if flag.NArg() != 1 || *describe && *source != "" {
		fmt.Fprintln(os.Stderr, "usage: verify [-describe | -source list.json] expected.json")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), *source, *describe); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path, source string, describe bool) error {
	var request struct {
		Zone evidence.Zone
		Sets []evidence.Set
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		return errors.New("expected a local JSON comparison file")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&request) != nil {
		return errors.New("invalid comparison file")
	}
	z := request.Zone
	sets, err := z.Index(request.Sets)
	if err != nil {
		return err
	}
	if describe {
		fmt.Println("Source namespace", z.Namespace())
		fmt.Println("TXT owner", z.OwnerID())
		for _, id := range slices.Sorted(maps.Keys(sets)) {
			s := sets[id]
			fmt.Println(id, s.Domain, s.Type, evidence.MarkerName(s.Domain, s.Type), z.MarkerValue(s.Domain, s.Type))
		}
		return nil
	}
	if source != "" {
		list, err := os.ReadFile(source)
		if err != nil {
			return errors.New("cannot read source list")
		}
		if err := z.CheckSource(request.Sets, list); err != nil {
			return err
		}
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return errors.New("redirect the zone read-only token to standard input")
	}
	token, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
	if err != nil || len(token) > 4096 {
		clear(token)
		return errors.New("cannot read a bounded read-only token")
	}
	snapshot, err := cloudflare.Observe(context.Background(), z, bytes.TrimSpace(token))
	clear(token)
	if err != nil {
		return err
	}
	if err = snapshot.Verify(z, request.Sets, time.Now()); err != nil {
		return err
	}
	fmt.Printf("Verified %d provider sets or absences. Evidence expires at %s. Writer remains disabled.\n", len(sets), snapshot.Expires().UTC().Format(time.RFC3339))
	return nil
}
