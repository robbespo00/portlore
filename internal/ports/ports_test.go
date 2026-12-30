package ports

import (
	"net"
	"testing"
)

func TestNext(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "0.0.0.0:0"} {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		busy := ln.Addr().(*net.TCPAddr).Port
		if Bindable(busy) {
			t.Errorf("%s: port %d is in use but reported as bindable", addr, busy)
		}
		reserved := 0
		got, err := Next(busy, func(p int) bool {
			if reserved == 0 && p > busy {
				reserved = p
			}
			return p == reserved
		})
		if err != nil || got <= busy || got == reserved {
			t.Errorf("%s: Next(%d) = %d, %v (reserved %d)", addr, busy, got, err, reserved)
		}
		ln.Close()
	}
}

func TestNextLimits(t *testing.T) {
	if _, err := Next(0, func(int) bool { return false }); err == nil {
		t.Error("port 0 should be rejected")
	}
	if _, err := Next(65000, func(int) bool { return true }); err != ErrNoneFree {
		t.Errorf("err = %v", err)
	}
	if got, _ := Next(6000, func(p int) bool { return false }); got == 6000 {
		t.Error("6000 is blocked by browsers and should be skipped")
	}
}
