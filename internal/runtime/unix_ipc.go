package runtime

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func checkAliasParent() error {
	var st unix.Stat_t
	if err := unix.Lstat("/tmp", &st); err != nil {
		return err
	}
	if st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0 {
		return errors.New("Unix execution requires a protected root-owned /tmp")
	}
	return nil
}

// Python's forkserver appends a private socket name to TMPDIR. Keep its
// pathname short. A pre-existing alias is never adopted. GDAC_TMP
// continues to name the actual scratch. IPC uses host permissions.
func (s Session) tmpAlias() string {
	sum := sha256.Sum256([]byte(s.Work))
	return fmt.Sprintf("/tmp/gdac-%x", sum[:16])
}

func (s Session) startIPC() error {
	if s.Unix == nil {
		return nil
	}
	if s.Tmp != filepath.Join(s.Work, "tmp") {
		return errors.New("invalid private scratch binding")
	}
	if err := checkAliasParent(); err != nil {
		return err
	}
	return os.Symlink(s.Tmp, s.tmpAlias())
}

func (s Session) removeAlias() error {
	if s.Unix == nil {
		return nil
	}
	if err := checkAliasParent(); err != nil {
		return err
	}
	alias := s.tmpAlias()
	var st unix.Stat_t
	if err := unix.Lstat(alias, &st); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFLNK {
		return errors.New("unexpected temporary alias owner or type")
	}
	dst, err := os.Readlink(alias)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || dst != s.Tmp {
		return errors.New("unexpected temporary alias target")
	}
	if err := os.Remove(alias); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
