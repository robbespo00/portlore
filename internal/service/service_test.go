package service

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestDefinitions(t *testing.T) {
	command := []string{"/Users/R&D/bin/portlore", "serve", "--port", "7117"}

	path, plist, err := definition("darwin", "/Users/R&D", command)
	if err != nil || path != "/Users/R&D/Library/LaunchAgents/"+label+".plist" {
		t.Errorf("path %q, err %v", path, err)
	}
	if !strings.Contains(plist, "<string>/Users/R&amp;D/bin/portlore</string>") {
		t.Errorf("plist is not escaped:\n%s", plist)
	}
	for d := xml.NewDecoder(strings.NewReader(plist)); ; {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("invalid XML: %v", err)
		}
	}

	_, unit, _ := definition("linux", "/home/ada", []string{"/opt/my tools/portlore", "serve"})
	if !strings.Contains(unit, `ExecStart="/opt/my tools/portlore" "serve"`) {
		t.Errorf("unit:\n%s", unit)
	}

	if _, _, err := definition("windows", "", command); !errors.Is(err, ErrUnsupported) {
		t.Errorf("err = %v", err)
	}
}
