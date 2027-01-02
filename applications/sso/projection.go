package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

type fields = map[string]any
type object = u.Unstructured

func key(o *object) string          { return o.GetNamespace() + "/" + o.GetName() }
func spec(o *object) fields         { s, _ := o.Object["spec"].(fields); return s }
func str(s fields, k string) string { v, _ := s[k].(string); return v }
func list(s fields, k string) []any { v, _ := s[k].([]any); return v }

// Pocket ID has one global namespace for claims and policies. Keep their
// identifiers bounded even for long or identically named Kubernetes clients.
func identity(k string) string { return fmt.Sprintf("chomage_%x", sha256.Sum256([]byte(k))) }

var grantName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

func validClient(s fields) bool {
	// The ConfigMap and the direct resource share the same closed v1 schema.
	for key := range s {
		switch key {
		case "identifier":
			if !grantName.MatchString(str(s, key)) {
				return false
			}
		case "displayName", "secretName", "permissions", "redirectUris":
		default:
			return false
		}
	}
	display := str(s, "displayName")
	if strings.TrimSpace(display) == "" || utf8.RuneCountInString(display) > 50 || len(validation.IsDNS1123Subdomain(str(s, "secretName"))) != 0 {
		return false
	}
	if len(list(s, "permissions")) == 0 || len(list(s, "redirectUris")) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range list(s, "permissions") {
		perm, _ := v.(fields)
		for key, val := range perm {
			if _, ok := val.(string); !ok || (key != "name" && key != "description") {
				return false
			}
		}
		name := str(perm, "name")
		if !grantName.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	for _, v := range list(s, "redirectUris") {
		raw, _ := v.(string)
		uri, err := url.Parse(raw)
		if err != nil || !strings.HasPrefix(raw, "https://") || uri.Hostname() == "" || uri.User != nil || strings.ContainsAny(raw, "*# \\") {
			return false
		}
	}
	return true
}

// Logical names select existing Kubernetes clients. An empty target marks
// an ambiguous identifier, regardless of inventory order.
func logicalClients(catalog map[string]*object) map[string]string {
	targets := map[string]string{}
	for k, c := range catalog {
		id := str(spec(c), "identifier")
		if id == "" {
			continue
		}
		if _, found := targets[id]; found {
			targets[id] = ""
		} else {
			targets[id] = k
		}
	}
	return targets
}

// Resolve each permission independently. Missing declarations are normal
// when a group is installed before the applications it refers to.
func groupGrants(g *object, catalog map[string]*object, targets map[string]string) (map[string][]string, fields) {
	condition := fields{"type": "GrantsResolved", "status": "True", "reason": "Resolved"}
	var problems []string
	report := func(reason, detail string) {
		if condition["status"] == "True" {
			condition["status"] = "False"
			condition["reason"] = reason
		} else if condition["reason"] != reason {
			condition["reason"] = "MultipleIssues"
		}
		// Bound status growth when many grants are waiting on one client.
		if len(problems) < 10 {
			problems = append(problems, reason+" "+detail)
		} else if len(problems) == 10 {
			problems = append(problems, "…")
		}
	}
	grants := map[string][]string{}
	for _, entry := range list(spec(g), "grants") {
		grant := entry.(fields)
		name := str(grant, "client")
		k, found := targets[name]
		if ref, ok := grant["clientRef"].(fields); ok {
			k = str(ref, "namespace") + "/" + str(ref, "name")
			name = k
		} else if found && k == "" {
			report("AmbiguousClient", name)
			continue
		}
		client := catalog[k]
		if client == nil {
			report("ClientNotFound", name)
			continue
		}
		for _, perm := range list(grant, "permissions") {
			if !slices.ContainsFunc(list(spec(client), "permissions"), func(v any) bool { return v.(fields)["name"] == perm }) {
				report("UnknownPermission", name+"/"+perm.(string))
				continue
			}
			grants[k] = append(grants[k], perm.(string))
		}
	}
	for k, perms := range grants {
		slices.Sort(perms)
		grants[k] = slices.Compact(perms)
	}
	if len(problems) > 0 {
		condition["message"] = strings.Join(problems, ", ")
	}
	return grants, condition
}

// Pocket ID merges custom claims from every membership, even groups that
// cannot authorize this client. Give each distinct grant set its own key so
// a stale group cannot add old permissions through another group's login.
func claimKeys(groups []*object, grants map[string]map[string][]string) map[string]string {
	byClient := map[string]fields{}
	for _, g := range groups {
		for k, permissions := range grants[g.GetName()] {
			if byClient[k] == nil {
				byClient[k] = fields{}
			}
			byClient[k][g.GetName()] = fields{"uid": string(g.GetUID()), "permissions": permissions, "members": spec(g)["members"]}
		}
	}
	keys := map[string]string{}
	for k, contributors := range byClient {
		// JSON sorts map keys, independently of the Kubernetes list order.
		data, _ := json.Marshal(contributors)
		keys[k] = identity(k + "/" + string(data))
	}
	return keys
}

func groupSpec(g *object, grants map[string][]string, claimKeys map[string]string) fields {
	s := spec(g)
	out := fields{"friendlyName": s["displayName"], "name": g.GetName()}
	if _, managed := s["members"]; managed {
		names := []any{}
		for _, m := range list(s, "members") {
			names = append(names, m.(fields)["username"])
		}
		out["users"] = fields{"usernames": names}
	}
	claims := []any{}
	for _, k := range slices.Sorted(maps.Keys(grants)) {
		value, _ := json.Marshal(grants[k])
		claims = append(claims, fields{"key": claimKeys[k], "value": string(value)})
	}
	out["customClaims"] = claims
	return out
}

func policySpec(k, claim string) fields {
	mapping := func(name, source, value, scope string) fields {
		return fields{"claimName": name, "sourceType": source, "sourceValue": value, "scopes": []any{scope}, "idToken": true, "userInfo": true}
	}
	permissions := mapping("permissions", "custom_claim", claim, "openid")
	if claim == "" {
		permissions = mapping("permissions", "static", "[]", "openid")
	}
	// The built-in profile scope includes a wildcard for all custom claims.
	return fields{"name": identity(k), "inheritBuiltIn": false, "claimMappings": []any{
		mapping("preferred_username", "user_field", "username", "profile"),
		mapping("name", "user_field", "full_name", "profile"),
		mapping("email", "user_field", "email", "email"),
		mapping("email_verified", "user_field", "email_verified", "email"),
		permissions,
	}}
}

func clientSpec(c *object, ns string, groups []string) fields {
	s := spec(c)
	slices.Sort(groups)
	allowed := []any{} // nil or omitted opens the client to everyone.
	for _, name := range groups {
		allowed = append(allowed, fields{"namespace": ns, "name": name})
	}
	return fields{
		"name": s["displayName"], "clientID": identity(key(c)),
		"callbackUrls": s["redirectUris"], "allowedUserGroups": allowed,
		"claimMappingPolicyRef":      fields{"name": c.GetName()},
		"secret":                     fields{"name": s["secretName"], "enabled": true, "storeClientSecret": true},
		"accessTokenDurationMinutes": int64(60), "refreshTokenDurationMinutes": int64(43200),
		"deviceCodeEnabled": false, "isPublic": false, "pkceEnabled": false,
		"requiresPushedAuthorizationRequests": false, "requiresReauthentication": false, "skipConsent": false,
	}
}

func userSpec(o *object) fields {
	out := fields{"admin": false, "disabled": false, "loginCodeOnCreate": false}
	for _, k := range []string{"username", "email", "firstName", "lastName"} {
		if v := str(spec(o), k); v != "" {
			out[k] = fields{"value": v}
		}
	}
	return out
}
