package engine

import (
	"reflect"
	"testing"
)

func TestParseMissing(t *testing.T) {
	out := `	linux-vdso.so.1 (0x0000ffff9e0c1000)
	libnss3.so => not found
	libglib-2.0.so.0 => /usr/lib/libglib-2.0.so.0 (0x0000ffff9d000000)
	libgbm.so.1 => not found
`
	if got := parseMissing(out); !reflect.DeepEqual(got, []string{"libnss3.so", "libgbm.so.1"}) {
		t.Fatalf("got %v", got)
	}
	if got := parseMissing("\tlibc.so.6 => /usr/lib/libc.so.6\n"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestPackageListsCoverEveryManager(t *testing.T) {
	for _, pm := range pkgManagers {
		if len(pm.pkgs) < 10 || len(pm.install) < 2 {
			t.Fatalf("%s: too few packages or no install command", pm.bin)
		}
	}
}
