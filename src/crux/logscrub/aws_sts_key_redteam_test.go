package logscrub

import (
	"strings"
	"testing"
)

// TestAWSSessionKeyIDMasked pins that the temporary (ASIA) AWS access key ID
// shape is masked the same way as the long-lived (AKIA) one. Only AKIA was
// covered by a test, so narrowing the pattern to AKIA alone would leave
// short-lived STS key IDs visible in logs and egress bodies.
func TestAWSSessionKeyIDMasked(t *testing.T) {
	cases := map[string]string{
		"long-lived":      "AKIAABCDEFGHIJKLMNOP",
		"session":         "ASIAABCDEFGHIJKLMNOP",
		"session in env":  "AWS_ACCESS_KEY_ID=ASIAABCDEFGHIJKLMNOP",
		"session in json": `{"AccessKeyId":"ASIAABCDEFGHIJKLMNOP"}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if out := ScrubString(in); strings.Contains(out, "ABCDEFGHIJKLMNOP") {
				t.Fatalf("ScrubString left the key ID visible: %q", out)
			}
			if out := ScrubString(in, WithMarkers()); !strings.Contains(out, "<redacted:aws-access-key>") {
				t.Fatalf("marked scrub did not name the category: %q", out)
			}
			if category, found := FindSecret(in); !found || category != "aws-access-key" {
				t.Fatalf("FindSecret = %q, %v; want aws-access-key, true", category, found)
			}
		})
	}
}
