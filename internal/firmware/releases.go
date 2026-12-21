package firmware

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
)

const versionsURL = "https://downloads.openwrt.org/.versions.json"

var stable = regexp.MustCompile(`^([0-9]{2}\.(?:0[1-9]|1[0-2]))\.(0|[1-9][0-9]{0,5})$`)

// 只在当前稳定分支比较数字补丁号. 跨分支迁移和预览版本需要另行核对兼容性.
func newer(current, next string) bool {
	from, to := stable.FindStringSubmatch(current), stable.FindStringSubmatch(next)
	if from == nil || to == nil || from[1] != to[1] {
		return false
	}
	a, _ := strconv.Atoi(from[2])
	b, _ := strconv.Atoi(to[2])
	return b > a
}

func (c *Client) Latest(ctx context.Context, d Device) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionsURL, nil)
	if err != nil {
		return "", errReleases
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errReleases
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errReleases
	}
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var versions struct {
		Stable    string `json:"stable_version"`
		OldStable string `json:"oldstable_version"`
	}
	if err != nil || len(data) > limit || json.Unmarshal(data, &versions) != nil || !stable.MatchString(versions.Stable) {
		return "", errReleases
	}
	for _, version := range []string{versions.Stable, versions.OldStable} {
		if newer(d.Current, version) || version == d.Current && version != "" {
			return version, nil
		}
	}
	return "", errBranch
}
