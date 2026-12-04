//go:build darwin

package reminders

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// HelperRequirement is the designated requirement of the signed helper.
const HelperRequirement = `identifier "io.github.thomascrouzet.icloud-mcp.reminders" and anchor apple generic and certificate leaf[subject.OU] = "7LJSG2GM3X"`

const (
	codesignPath    = "/usr/bin/codesign"
	codesignTimeout = 5 * time.Second
)

// darwinVerifier checks the socket file, the peer uid, and the code
// signature of the peer process. It caches one verified process, keyed by
// pid and start time, so a reused pid does not inherit the result.
type darwinVerifier struct {
	mu       sync.Mutex
	verified processKey
}

type processKey struct {
	pid   int
	start unix.Timeval
}

func platformVerifier() PeerVerifier { return &darwinVerifier{} }

func (v *darwinVerifier) VerifyPeer(ctx context.Context, conn *net.UnixConn, socket string) error {
	uid := os.Getuid()
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&fs.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		return errors.New("socket file check failed")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != uid {
		return errors.New("socket owner check failed")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var pid int
	var credErr, pidErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		pid, pidErr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return err
	}
	if credErr != nil || cred == nil || int(cred.Uid) != uid {
		return errors.New("peer uid check failed")
	}
	if pidErr != nil || pid <= 1 {
		return errors.New("peer pid check failed")
	}
	key, err := processIdentity(pid)
	if err != nil {
		return err
	}
	v.mu.Lock()
	cached := v.verified == key
	v.mu.Unlock()
	if cached {
		return nil
	}
	if err := verifySignature(ctx, pid); err != nil {
		return err
	}
	// Read the start time again: the pid must still name the same process.
	after, err := processIdentity(pid)
	if err != nil || after != key {
		return errors.New("peer process changed during the check")
	}
	v.mu.Lock()
	v.verified = key
	v.mu.Unlock()
	return nil
}

func processIdentity(pid int) (processKey, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || int(info.Proc.P_pid) != pid {
		return processKey{}, errors.New("peer process lookup failed")
	}
	return processKey{pid: pid, start: info.Proc.P_starttime}, nil
}

func verifySignature(ctx context.Context, pid int) error {
	checkCtx, cancel := context.WithTimeout(ctx, codesignTimeout)
	defer cancel()
	command := exec.CommandContext(checkCtx, codesignPath, "--verify", "--strict", "-R="+HelperRequirement, strconv.Itoa(pid)) // #nosec G204 -- fixed binary and requirement
	if err := command.Run(); err != nil {
		return errors.New("peer code signature check failed")
	}
	return nil
}
