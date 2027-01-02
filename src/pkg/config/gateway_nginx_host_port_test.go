package config

import (
	"regexp"
	"strings"
	"testing"
)

// gatewayForwardedHost returns the Host the gateway sends upstream for path
// when the browser sent hostHeader. It evaluates the two parts of nginx.conf
// that decide it: the proxy_set_header in effect at path's location, and the
// $hive_request_port map that header uses.
func gatewayForwardedHost(t *testing.T, path, hostHeader string) string {
	t.Helper()
	lines, blocks := parseNginxBlocks(t, readNginxConf(t))

	server := -1
	port := ""
	for i := range blocks {
		switch blocks[i].header {
		case "server":
			server = i
		case "map $http_host $hive_request_port":
			for _, raw := range lines[blocks[i].start+1 : blocks[i].end] {
				fields := strings.Fields(strings.TrimSuffix(strings.TrimSpace(raw), ";"))
				if len(fields) != 2 || !strings.HasPrefix(fields[0], `"~`) {
					continue
				}
				// Go spells nginx's (?<name>...) as (?P<name>...).
				pattern := strings.ReplaceAll(strings.Trim(fields[0], `"`)[1:], "(?<", "(?P<")
				re := regexp.MustCompile(pattern)
				if match := re.FindStringSubmatch(hostHeader); match != nil {
					group := re.SubexpIndex(strings.TrimPrefix(fields[1], "$"))
					if group < 0 {
						t.Fatalf("map value %s is not a capture of %s", fields[1], fields[0])
					}
					port = match[group]
				}
			}
		}
	}
	if server == -1 {
		t.Fatal("nginx.conf has no server block")
	}

	// proxy_set_header is inherited only by a block that declares none.
	value := ""
	for block := selectedLocation(t, blocks, server, path); block != -1; block = blocks[block].parent {
		directives := directDirectives(lines, blocks, block, "proxy_set_header")
		if len(directives) == 0 {
			continue
		}
		for _, directive := range directives {
			if len(directive) == 3 && strings.EqualFold(directive[1], "Host") {
				value = directive[2]
			}
		}
		break
	}
	if value == "" {
		t.Fatalf("no Host header is set for %s", path)
	}

	// nginx's $host is the lowercased Host header without its port.
	host := strings.ToLower(regexp.MustCompile(`:[0-9]+$`).ReplaceAllString(hostHeader, ""))
	value = strings.ReplaceAll(value, "$hive_request_port", port)
	value = strings.ReplaceAll(value, "$host", host)
	if strings.Contains(value, "$") {
		t.Fatalf("Host header for %s uses a variable this test does not know: %s", path, value)
	}
	return value
}

// A hive opened on a port of its own must learn that port: the contributor
// page builds HIVE_HUB, hubURL and the Forager link from the Host the gateway
// forwards (#29685). Without a port in the request nothing is added, so hives
// on a standard port or behind the hub keep their addresses.
func TestGatewayForwardsRequestPort(t *testing.T) {
	for _, path := range []string{"/contribute", "/sso", "/api/contribute/ws", "/api/auth/token"} {
		for hostHeader, want := range map[string]string{
			"bluefin-1:3001":               "bluefin-1:3001",
			"Hive.Example:8443":            "hive.example:8443",
			"192.0.2.7:3001":               "192.0.2.7:3001",
			"[::1]:3001":                   "[::1]:3001",
			"bluefin-1":                    "bluefin-1",
			"[::1]":                        "[::1]",
			"my-hive.hive.hivecommons.dev": "my-hive.hive.hivecommons.dev",
		} {
			if got := gatewayForwardedHost(t, path, hostHeader); got != want {
				t.Errorf("%s with Host %q reaches the hive as %q, want %q", path, hostHeader, got, want)
			}
		}
	}
}
