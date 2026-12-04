package argojob

import (
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func holdPeerProcess(conn net.Conn) (holdProcess, error) {
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return holdProcess{}, fmt.Errorf("hold peer credentials unavailable")
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return holdProcess{}, err
	}
	var peer *syscall.Ucred
	var credentialErr error
	err = raw.Control(func(fd uintptr) {
		peer, credentialErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || credentialErr != nil || peer == nil || peer.Pid <= 0 {
		return holdProcess{}, fmt.Errorf("hold peer credentials unavailable")
	}
	return holdProcessIdentity(peer.Pid)
}

func holdProcessIdentity(pid int32) (holdProcess, error) {
	f, err := os.OpenFile(fmt.Sprintf("/proc/%d/stat", pid), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return holdProcess{}, err
	}
	defer f.Close()
	var filesystem syscall.Statfs_t
	if syscall.Fstatfs(int(f.Fd()), &filesystem) != nil || filesystem.Type != procFilesystem {
		return holdProcess{}, fmt.Errorf("hold process stat is not procfs")
	}
	stat, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil || !strings.HasPrefix(string(stat), strconv.Itoa(int(pid))+" (") {
		return holdProcess{}, fmt.Errorf("hold process stat unavailable")
	}
	// comm may contain spaces and parentheses; starttime is field 22.
	end := strings.LastIndexByte(string(stat), ')')
	if end < 0 {
		return holdProcess{}, fmt.Errorf("hold process stat invalid")
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 20 {
		return holdProcess{}, fmt.Errorf("hold process stat incomplete")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	p := holdProcess{PID: pid, Start: start}
	if err != nil || !p.valid() {
		return holdProcess{}, fmt.Errorf("hold process start unavailable")
	}
	return p, nil
}
