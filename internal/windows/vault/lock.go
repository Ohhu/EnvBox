//go:build windows

package vault

import (
	"errors"
	"github.com/Ohhu/EnvBox/internal/windows/fsx"
)

var ErrConflict = errors.New("vault: 配置库已被其他操作修改，请刷新后重试")
var ErrBusy = fsx.ErrBusy

// WithWriteLock serializes first-time key creation and all writes to the same vault.
func (s *Store) WithWriteLock(fn func(*Store) error) error {
	if s.writeLocked {
		return fn(s)
	}
	return fsx.WithExclusiveLock(s.Path, func() error {
		locked := *s
		locked.writeLocked = true
		return fn(&locked)
	})
}
