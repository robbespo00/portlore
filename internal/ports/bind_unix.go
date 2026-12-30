//go:build unix

package ports

import "syscall"

// Bindable reports whether a server could bind port right now. Every address
// a dev server may choose is tried, because macOS lets a wildcard and a
// loopback listener share the same port number.
//
// It binds without listening: a listening wildcard socket, however brief, can
// make the macOS firewall ask the user for permission.
func Bindable(port int) bool {
	loopback6 := [16]byte{15: 1}
	for _, addr := range []syscall.Sockaddr{
		&syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}},
		&syscall.SockaddrInet4{Port: port},
		&syscall.SockaddrInet6{Port: port, Addr: loopback6},
		&syscall.SockaddrInet6{Port: port},
	} {
		if !canBind(addr) {
			return false
		}
	}
	return true
}

func canBind(addr syscall.Sockaddr) bool {
	family := syscall.AF_INET
	if _, ok := addr.(*syscall.SockaddrInet6); ok {
		family = syscall.AF_INET6
	}
	fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
	if err != nil {
		return family == syscall.AF_INET6 // no IPv6 on this machine
	}
	defer syscall.Close(fd)
	// Ignore connections left in TIME_WAIT, as servers do.
	_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	if family == syscall.AF_INET6 {
		_ = syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 1)
	}
	err = syscall.Bind(fd, addr)
	return err == nil || family == syscall.AF_INET6 && err == syscall.EADDRNOTAVAIL
}
