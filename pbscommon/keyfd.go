package pbscommon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// ReadFD reads everything from an open file descriptor and closes it, as the
// official client reads --keyfd and --master-pubkey-fd.
func ReadFD(fd int) ([]byte, error) {
	if fd < 0 {
		return nil, fmt.Errorf("file descriptor %d", fd)
	}
	f := os.NewFile(uintptr(fd), fmt.Sprintf("fd %d", fd))
	if f == nil {
		return nil, fmt.Errorf("file descriptor %d is not open", fd)
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

// ParseKeyConfig reads a key file's content (LoadKeyConfig without the file).
func ParseKeyConfig(raw []byte) (*KeyConfig, error) {
	cfg := &KeyConfig{}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("unable to parse the key: %w", err)
	}
	if cfg.Data == "" {
		return nil, errors.New("the key contains no key data")
	}
	return cfg, nil
}
