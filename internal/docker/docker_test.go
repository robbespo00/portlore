package docker

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	out := `{"Names":"shop-db-1","Image":"postgres:16","Ports":"127.0.0.1:5432->5432/tcp","Labels":"com.docker.compose.project=shop,com.docker.compose.service=db,com.docker.compose.project.working_dir=/w/shop"}
{"Names":"queue","Image":"redis","Ports":"6379/tcp","Labels":""}
{"Names":"minio","Image":"minio/minio","Ports":"0.0.0.0:9000-9001->9000-9001/tcp, [::]:9000-9001->9000-9001/tcp, 0.0.0.0:53->53/udp","Labels":""}
not json
`
	want := []Container{
		{Name: "shop-db-1", Image: "postgres:16", Ports: []int{5432}, ComposeProject: "shop", ComposeService: "db", ComposeDir: "/w/shop"},
		{Name: "minio", Image: "minio/minio", Ports: []int{9000, 9001}, Exposed: true},
	}
	if got := parse([]byte(out)); !reflect.DeepEqual(got, want) {
		t.Errorf("parse =\n%+v\nwant\n%+v", got, want)
	}
}

func TestIsProxy(t *testing.T) {
	for exe, want := range map[string]bool{
		"/Applications/Docker.app/Contents/MacOS/com.docker.backend": true,
		"/Applications/OrbStack.app/Contents/MacOS/OrbStack Helper":  true,
		"docker-proxy": true,
		"node":         false,
	} {
		if got := IsProxy(exe); got != want {
			t.Errorf("IsProxy(%q) = %v", exe, got)
		}
	}
}
