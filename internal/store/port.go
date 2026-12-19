package store

import (
	"context"
	"errors"
)

const DefaultPort = 8080

const portSchema = `
ALTER TABLE settings ADD COLUMN port INTEGER NOT NULL DEFAULT 8080 CHECK (port BETWEEN 1 AND 65535);
PRAGMA user_version = 6;
`

var errPort = errors.New("port must be a browser-accessible HTTP port between 1 and 65535")

// 过滤浏览器会直接阻止的 HTTP 端口, 避免保存后失去管理入口.
// https://fetch.spec.whatwg.org/#port-blocking
func ValidPort(port int) bool {
	switch port {
	case 1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 69, 77, 79, 87, 95,
		101, 102, 103, 104, 109, 110, 111, 113, 115, 117, 119, 123, 135, 137, 139, 143, 161,
		179, 389, 427, 465, 512, 513, 514, 515, 526, 530, 531, 532, 540, 548, 554, 556, 563,
		587, 601, 636, 989, 990, 993, 995, 1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060,
		5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080:
		return false
	}
	return port >= 1 && port <= 65535
}

func readPort(ctx context.Context, q queryer) (int, error) {
	var port int
	if err := q.QueryRowContext(ctx, "SELECT port FROM settings WHERE id=1").Scan(&port); err != nil {
		return 0, err
	}
	if !ValidPort(port) {
		return 0, errPort
	}
	return port, nil
}

func (s *Store) Port(ctx context.Context) (int, error) {
	return readPort(ctx, s.db)
}

func (s *Store) SetPort(ctx context.Context, port int) error {
	if !ValidPort(port) {
		return errPort
	}
	_, err := s.db.ExecContext(ctx, "UPDATE settings SET port=? WHERE id=1", port)
	return err
}
