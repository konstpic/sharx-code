package sub

import (
	"net/url"
	"testing"

	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/database/testdb"
)

func TestAuditXHTTP(t *testing.T) {
	testdb.New(t)
	for _, p := range []model.Protocol{model.VLESS, model.Trojan} {
		t.Run(string(p), func(t *testing.T) {
			s := &SubService{address: "example.test"}
			for _, tc := range []struct{ settings, path, mode string }{
				{`{"path":"/demo"}`, "/demo", "auto"},
				{`{}`, "", "auto"},
				{`{"mode":"packet-up"}`, "", "packet-up"},
			} {
				in := &model.Inbound{Protocol: p, Enable: true, SubHostsSet: true, Port: 443, Settings: "{}", StreamSettings: `{"network":"xhttp","xhttpSettings":` + tc.settings + `}`}
				link := s.getLinkWithClient(in, &model.ClientEntity{Name: "sample", UUID: "00000000-0000-4000-8000-000000000001", Password: "fixture"})
				u, err := url.Parse(link)
				if err != nil || u.Hostname() != "example.test" || u.Query().Get("mode") != tc.mode || u.Query().Get("path") != tc.path {
					t.Errorf("wrong export for %s: %q, err=%v", tc.settings, link, err)
				}
			}
		})
	}
}
