package profile

import (
	"encoding/json"
	"testing"
)

// src/shared/tuicProfile.ts has no test file, so the conformance run cannot
// cover it. Each want below is what the TS buildTUICProfile returns for the
// same input, as JSON.stringify prints it (key order and absent keys included).
func TestBuildTUICProfileMatchesTS(t *testing.T) {
	for _, c := range []struct{ in, nodeIP, want string }{
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2"}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"192.0.2.10","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"tuic.node.example.com"}`},
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2","remoteIp":"198.51.100.4"}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"198.51.100.4","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"tuic.node.example.com"}`},
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2","remoteIp":"   "}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"192.0.2.10","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"tuic.node.example.com"}`},
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2","remoteIp":"tuic.node.example.com"}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"192.0.2.10","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"tuic.node.example.com"}`},
		{`{"remoteHost":" 198.51.100.7 ","remotePort":8443,"uuid":"u-1","password":"hunter2"}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"198.51.100.7","remotePort":8443,"uuid":"u-1","password":"hunter2"}`},
		{`{"remoteHost":"2001:db8::7","remotePort":8443,"uuid":"u-1","password":"hunter2","remoteIp":"x.example"}`, " 192.0.2.10 ",
			`{"localPort":0,"remoteHost":"2001:db8::7","remotePort":8443,"uuid":"u-1","password":"hunter2"}`},
		{`{"remoteHost":"","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"  "}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"192.0.2.10","remotePort":8443,"uuid":"u-1","password":"hunter2"}`},
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":" cover.example.com ","pinSha256":"abc123==","targetHost":"10.10.1.1","targetPort":51821}`, "192.0.2.10",
			`{"localPort":0,"remoteHost":"192.0.2.10","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"cover.example.com","pinSha256":"abc123==","targetHost":"10.10.1.1","targetPort":51821}`},
		{`{"remoteHost":"tuic.node.example.com","remotePort":8443,"uuid":"u-1","password":"hunter2","pinSha256":"","targetHost":"","targetPort":0}`, "",
			`{"localPort":0,"remoteHost":"","remotePort":8443,"uuid":"u-1","password":"hunter2","serverName":"tuic.node.example.com"}`},
	} {
		var in TUICServerInfo
		if err := json.Unmarshal([]byte(c.in), &in); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(BuildTUICProfile(in, c.nodeIP))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("BuildTUICProfile(%s, %q)\n got %s\nwant %s", c.in, c.nodeIP, got, c.want)
		}
	}
}
