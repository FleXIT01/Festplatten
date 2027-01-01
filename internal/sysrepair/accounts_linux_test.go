package sysrepair

import "testing"

func TestRebuildPasswd(t *testing.T) {
	got := rebuildPasswd("root:*:0:0:root:/root:/bin/bash\ndaemon:*:1:1:daemon:/usr/sbin:/usr/sbin/nologin\nkaputt\n",
		"root:*:1::::::\ndaemon:*:1::::::\nsyslog:!:1::::::\n_apt:!:1::::::\nanna:$y$x:1::::::\nbert:$y$x:1::::::\nfremd:!:1::::::\n",
		map[string]int{"root": 0, "syslog": 102, "bert": 1001, "anna": 1000, "fremd": 1}, []account{{"anna", 1000, 1000}}, "/bin/bash")
	want := `root:x:0:0::/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
anna:x:1000:1000::/home/anna:/bin/bash
syslog:x:102:102::/nonexistent:/usr/sbin/nologin
bert:x:1001:1001::/home/bert:/bin/bash
_apt:x:999:65534::/nonexistent:/usr/sbin/nologin
fremd:x:998:1::/nonexistent:/usr/sbin/nologin
`
	if got != want {
		t.Errorf("\n%s", got)
	}
	// Ist auch /etc/shadow weg, bleiben wenigstens root und die Benutzer mit eigenem Ordner.
	if got := rebuildPasswd("", "", nil, []account{{"anna", 1000, 100}}, "/bin/sh"); got != "root:x:0:0::/root:/bin/sh\nanna:x:1000:100::/home/anna:/bin/sh\n" {
		t.Errorf("\n%s", got)
	}
}
