package main

import "testing"

func TestMountIdentity(t *testing.T) {
	for _, tc := range []struct {
		line            string
		ready, conflict bool
	}{
		{"unimich /test fuse.unimich ro,user_id=1000,allow_other 0 0", true, false},
		{"unimich /test2 fuse.unimich ro,user_id=1000 0 0", false, false},
		{"unimich /test fuse.unimich rw,user_id=1000 0 0", false, true},
		{"unimich /test fuse.unimich ro,user_id=10001 0 0", false, true},
		{"other /test fuse.other ro,user_id=1000 0 0", false, true},
		{"/dev/disk /test ext4 ro 0 0", false, true},
	} {
		ready, err := mountIdentity(tc.line, "/test", 1000)
		if ready != tc.ready || (err != nil) != tc.conflict {
			t.Fatal(tc, ready, err)
		}
	}
}
