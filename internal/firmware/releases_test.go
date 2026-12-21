package firmware

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (rt releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestMaintenanceReleases(t *testing.T) {
	const versions = `{"stable_version":"25.12.10","oldstable_version":"24.10.8","upcoming_version":"26.01.0-rc1","versions_list":["25.12.11-rc1"]}`
	for _, tc := range []struct {
		current, response, want string
		code                    int
		err                     error
	}{
		{"25.12.9", versions, "25.12.10", 200, nil},
		{"24.10.7", versions, "24.10.8", 200, nil},
		{"24.10.8", versions, "24.10.8", 200, nil},
		{"25.12.10", versions, "25.12.10", 200, nil},
		{"25.12.11", versions, "", 200, errBranch},
		{"23.05.0", versions, "", 200, errBranch},
		{"SNAPSHOT", versions, "", 200, errBranch},
		{"25.12.1", `{"stable_version":"25.12.2-rc1"}`, "", 200, errReleases},
		{"25.12.1", versions + strings.Repeat(" ", 128<<10), "", 200, errReleases},
		{"25.12.1", versions, "", 503, errReleases},
		{"25.12.1", versions, "", 302, errReleases},
	} {
		c := New(nil)
		c.http.Transport = releaseTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodGet || r.URL.String() != versionsURL {
				t.Fatalf("unexpected request %v", r.URL)
			}
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.response)), Header: http.Header{"Location": {"https://other.example"}}}, nil
		})
		got, err := c.Latest(t.Context(), Device{Current: tc.current})
		if got != tc.want || err != tc.err {
			t.Errorf("%s: %q %v", tc.current, got, err)
		}
	}
}
