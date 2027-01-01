package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"time"

	"golang.org/x/sys/unix"
)

const (
	ipcSockets = "private-sockets"
	ipcShm     = "private-shm"
)

// This runs only in a short-lived probe process or the per-Attempt
// broker. Unshare on a locked thread before changing any mount. All
// watchers inherit this namespace. Never allow the host's shared shm.
func mountPrivateShm(group uint32) error {
	goruntime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
		return err
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Lstat("/dev/shm", &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 {
		return errors.New("unsafe /dev/shm mount point")
	}
	opts := fmt.Sprintf("size=64m,nr_inodes=4096,mode=0770,uid=0,gid=%d", group)
	return unix.Mount("tmpfs", "/dev/shm", "tmpfs", unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_NOSUID, opts)
}

func probeIPC(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, exe, "__gdac-isolate", "probe-shm")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Dir = "/"
	err = cmd.Run()
	if err == nil {
		return ipcShm, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return ipcSockets, nil
	}
	return "", fmt.Errorf("private shared memory probe: %w", err)
}

func checkAliasParent() error {
	var st unix.Stat_t
	if err := unix.Lstat("/tmp", &st); err != nil {
		return err
	}
	if st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0 {
		return errors.New("Unix isolation requires a protected root-owned /tmp")
	}
	return nil
}

// Python's forkserver appends a private socket name to TMPDIR. Keep its
// pathname short without granting access to /tmp itself. A pre-existing
// alias is never adopted. GDAC_TMP continues to name the actual scratch.
func (s Session) tmpAlias() string {
	sum := sha256.Sum256([]byte(s.Work))
	return fmt.Sprintf("/tmp/gdac-%x", sum[:16])
}

func (s Session) startIPC() error {
	if s.IPC == "" {
		return nil
	}
	if s.Unix == nil || s.Tmp != filepath.Join(s.Work, "tmp") {
		return errors.New("invalid private scratch binding")
	}
	if s.IPC == ipcShm {
		if err := mountPrivateShm(s.Unix.UID); err != nil {
			return fmt.Errorf("private shared memory unavailable: %w", err)
		}
	} else if s.IPC != ipcSockets {
		return errors.New("invalid IPC policy")
	}
	if err := checkAliasParent(); err != nil {
		return err
	}
	return os.Symlink(s.Tmp, s.tmpAlias())
}

func (s Session) removeAlias() error {
	if s.IPC == "" {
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

func (s Session) permitIPC(fd, abi int) error {
	if s.IPC == "" {
		return nil
	}
	if s.Unix == nil || s.IPC != ipcSockets && s.IPC != ipcShm {
		return errors.New("invalid Unix IPC binding")
	}
	path, err := os.Readlink(s.tmpAlias())
	if err != nil || path != s.Tmp {
		return errors.New("lost temporary alias")
	}
	rights := uint64(unix.LANDLOCK_ACCESS_FS_MAKE_SOCK)
	if abi >= 9 {
		rights |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	if err := allowPath(fd, s.Tmp, llList|rights, false); err != nil {
		return err
	}
	if s.IPC == ipcShm {
		var st unix.Stat_t
		if err := unix.Lstat("/dev/shm", &st); err != nil {
			return err
		}
		if st.Mode != unix.S_IFDIR|0770 || st.Uid != 0 || st.Gid != s.Unix.UID {
			return errors.New("missing private shared memory binding")
		}
		return allowPath(fd, "/dev/shm", llRead|llWrite|unix.LANDLOCK_ACCESS_FS_MAKE_REG|unix.LANDLOCK_ACCESS_FS_REMOVE_FILE, false)
	}
	return nil
}
