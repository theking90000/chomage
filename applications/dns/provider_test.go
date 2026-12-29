package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Exercise factory.Select, provider discovery, credentials, actual wire changes,
// verification and a second pass without contacting a DNS account.
func TestFactoryProviders(t *testing.T) {
	for _, name := range []string{"cloudflare", "ovh", "aws"} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			writes := 0
			value := "old"
			fixture := func(r *http.Request) string {
				mu.Lock()
				defer mu.Unlock()
				path := r.URL.Path
				switch name {
				case "cloudflare":
					if page := r.URL.Query().Get("page"); page != "" && page != "1" {
						return `{"success":true,"result":[]}`
					}
					if r.Header.Get("Authorization") != "Bearer test" {
						t.Error("missing Cloudflare token")
					}
					switch {
					case strings.HasSuffix(path, "/zones"):
						return `{"success":true,"result":[{"id":"zone","name":"example.com","status":"active"}]}`
					case strings.HasSuffix(path, "/dns_records"):
						return fmt.Sprintf(`{"success":true,"result":[{"id":"external","name":"example.com","type":"TXT","ttl":300,"content":"keep"},{"id":"managed","name":"example.com","type":"TXT","ttl":300,"content":"%s"}]}`, value)
					case strings.HasSuffix(path, "/batch"):
						body, _ := io.ReadAll(r.Body)
						s := string(body)
						if strings.Contains(s, "external") || strings.Contains(s, "keep") || !strings.Contains(s, "managed") || !strings.Contains(s, "new") {
							t.Errorf("unexpected Cloudflare batch %s", s)
						}
						writes++
						value = "new"
						return `{"success":true,"result":{"deletes":[],"posts":[],"patches":[],"puts":[]}}`
					}
				case "ovh":
					if strings.HasSuffix(path, "/auth/time") {
						return "1790000000"
					}
					if r.Header.Get("X-Ovh-Application") != "test" {
						t.Error("missing OVH key")
					}
					switch {
					case strings.HasSuffix(path, "/domain/zone"):
						return `["example.com"]`
					case strings.HasSuffix(path, "/soa"):
						return `{"serial":123,"server":"ns.example.com."}`
					case strings.HasSuffix(path, "/record"):
						return "[1,2]"
					case strings.HasSuffix(path, "/refresh"):
						return "null"
					case strings.HasSuffix(path, "/record/1") && r.Method == "GET":
						return `{"zone":"example.com","fieldType":"TXT","ttl":300,"target":"\"keep\"","id":1}`
					case strings.HasSuffix(path, "/record/2"):
						if r.Method == "PUT" {
							body, _ := io.ReadAll(r.Body)
							if !strings.Contains(string(body), `\"new\"`) {
								t.Errorf("OVH update %s", body)
							}
							writes++
							value = "new"
							return "null"
						}
						return fmt.Sprintf(`{"zone":"example.com","fieldType":"TXT","ttl":300,"target":"\"%s\"","id":2}`, value)
					}
				case "aws":
					if !strings.Contains(r.Header.Get("Authorization"), "Credential=test/") {
						t.Error("missing AWS credentials")
					}
					switch {
					case strings.HasSuffix(path, "/hostedzone"):
						return `<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/Z123</Id><Name>example.com.</Name><Config><PrivateZone>false</PrivateZone></Config></HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`
					case strings.HasSuffix(path, "/rrset"):
						if r.Method == "POST" {
							body, _ := io.ReadAll(r.Body)
							s := string(body)
							if !strings.Contains(s, "UPSERT") || !strings.Contains(s, "keep") || !strings.Contains(s, "new") || strings.Contains(s, "old") {
								t.Errorf("Route53 change %s", s)
							}
							writes++
							value = "new"
							return `<ChangeResourceRecordSetsResponse><ChangeInfo><Id>/change/1</Id><Status>PENDING</Status></ChangeInfo></ChangeResourceRecordSetsResponse>`
						}
						return fmt.Sprintf(`<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>example.com.</Name><Type>TXT</Type><TTL>300</TTL><ResourceRecords><ResourceRecord><Value>"keep"</Value></ResourceRecord><ResourceRecord><Value>"%s"</Value></ResourceRecord></ResourceRecords></ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`, value)
					}
				}
				t.Errorf("unexpected request %s %s", r.Method, path)
				return "{}"
			}
			previous := http.DefaultTransport
			http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{Request: r, StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(fixture(r)))}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = previous })
			switch name {
			case "cloudflare":
				t.Setenv("CF_API_TOKEN", "test")
			case "ovh":
				for _, k := range []string{"OVH_APPLICATION_KEY", "OVH_APPLICATION_SECRET", "OVH_CONSUMER_KEY"} {
					t.Setenv(k, "test")
				}
			case "aws":
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, fixture(r)) }))
				defer server.Close()
				t.Setenv("AWS_ENDPOINT_URL_ROUTE_53", server.URL)
				t.Setenv("AWS_ACCESS_KEY_ID", "test")
				t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
				t.Setenv("AWS_REGION", "us-east-1")
				t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
			}
			b := &binding{Name: "example.com"}
			b.resolveRecord(name, "TXT", "old")
			b.Desired[0].Owned = true
			b.Previous = b.Desired
			z := zone{Name: b.Name, Provider: name, Bindings: []*binding{b}}
			for range 2 {
				b.resolveRecord(name, "TXT", "new")
				if reason := publish(t.Context(), z); reason != "Ready" || b.Reason != "Published" || !b.Desired[0].Owned {
					t.Fatalf("domain %s, binding %+v", reason, b)
				}
				b.Previous = b.Desired
			}
			if writes != 1 {
				t.Errorf("%d writes", writes)
			}
		})
	}
}

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
