package openwrt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"strings"
	"unicode/utf8"
)

// AccountVersion 仅对 root 的密码字段取摘要. 此值只在内存中参与会话校验.
func (c *Client) AccountVersion() ([32]byte, error) {
	f, err := os.Open(c.shadowPath)
	if err != nil {
		return [32]byte{}, errUnavailable
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		rest, ok := bytes.CutPrefix(lines.Bytes(), []byte("root:"))
		if !ok {
			continue
		}
		field, _, found := bytes.Cut(rest, []byte(":"))
		// rpcd 会放行未设密码的账号. 空口令和锁定标识均使已有会话失效.
		if !found || len(field) == 0 || field[0] == '!' || field[0] == '*' || bytes.Equal(field, []byte("x")) {
			return [32]byte{}, ErrUnauthorized
		}
		return sha256.Sum256(field), nil
	}
	if lines.Err() != nil {
		return [32]byte{}, errUnavailable
	}
	return [32]byte{}, ErrUnauthorized
}

// Authenticate 让 rpcd 校验口令, 并在登录期间检测密码变化.
func (c *Client) Authenticate(ctx context.Context, password string) ([32]byte, error) {
	if password == "" || strings.ContainsRune(password, 0) || !utf8.ValidString(password) {
		return [32]byte{}, ErrUnauthorized
	}
	before, err := c.AccountVersion()
	if err != nil {
		return [32]byte{}, err
	}
	if err := c.login(ctx, password); err != nil {
		return [32]byte{}, err
	}
	after, err := c.AccountVersion()
	if err != nil {
		return [32]byte{}, err
	}
	if before != after {
		return [32]byte{}, ErrUnauthorized
	}
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}
	return after, nil
}
