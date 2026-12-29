package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/konstpic/sharx-code/v2/balancer/spec"
	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"github.com/konstpic/sharx-code/v2/mesh"
	"github.com/konstpic/sharx-code/v2/mesh/protocol"
	"gorm.io/gorm"
)

type MeshSettings struct {
	Enabled      bool               `json:"enabled"`
	RelayAddress string             `json:"relay_address"`
	ProbePorts   []int              `json:"probe_ports"`
	SNI          string             `json:"sni"`
	Probes       []mesh.ProbeTarget `json:"probes,omitempty"`
	BalancerUUID string             `json:"balancer_uuid"`
	Interval     int                `json:"interval"`
	// MTU is the WireGuard MTU of the mesh links (1280..1420, unset = 1280);
	// with MTUAuto every link derives its own value from its underlay.
	MTU     int  `json:"mtu"`
	MTUAuto bool `json:"mtu_auto"`
	// MTUSet and MTUAutoSet report whether the request carried the field. A
	// client that predates the MTU settings omits both, and a save from it
	// keeps the stored values (as it does for Probes).
	MTUSet     bool `json:"-"`
	MTUAutoSet bool `json:"-"`
}

// UnmarshalJSON decodes over the current values and records which MTU fields
// the request carried.
func (c *MeshSettings) UnmarshalJSON(b []byte) error {
	type plain MeshSettings // no method set: does not recurse here
	if e := json.Unmarshal(b, (*plain)(c)); e != nil {
		return e
	}
	// Match the decoder's case-insensitive field handling. A JSON null
	// must not silently turn off auto mode or overwrite a stored MTU.
	var fields struct {
		MTU     json.RawMessage `json:"mtu"`
		MTUAuto json.RawMessage `json:"mtu_auto"`
	}
	if e := json.Unmarshal(b, &fields); e != nil {
		return e
	}
	if string(fields.MTU) == "null" || string(fields.MTUAuto) == "null" {
		return errors.New("параметры MTU не могут быть null")
	}
	c.MTUSet, c.MTUAutoSet = fields.MTU != nil, fields.MTUAuto != nil
	return nil
}

// enrolledEntry mirrors a row in mesh/enrolled.json. The Mesh controller
// persists it on enroll; we read it here to resolve exit nodes by mesh
// name and their public underlay host so we can match them against the
// panel's row in `nodes`.
type enrolledEntry struct {
	Node      string `json:"rw_node"`
	Transport string `json:"transport"`
	Role      string `json:"role"`
	Host      string `json:"host"`
	Overlay   string `json:"overlay"`
}

// ProbeInbound is one client-facing endpoint of a node: the port a client
// connects to and the TLS SNI (reality/tls serverName) the server answers
// with. Those are exactly the two values a TLS probe needs.
type ProbeInbound struct {
	ID       int    `json:"id"`
	Port     int    `json:"port"`
	SNI      string `json:"sni"`
	Protocol string `json:"protocol,omitempty"`
	Remark   string `json:"remark,omitempty"`
	Address  string `json:"address,omitempty"`
	// Universal marks an inbound that is published on every exit node.
	Universal bool `json:"universal,omitempty"`
	// Probeable tells whether the endpoint can answer a TLS probe at all:
	// only TLS/reality endpoints with a server name can.
	Probeable bool `json:"probeable"`
}

// ProbeNode is a mesh node together with the inbounds it publishes to
// clients. The Mesh settings page renders one card per node and lets the
// operator toggle which of its inbounds are probed.
type ProbeNode struct {
	Name     string         `json:"name"`
	Label    string         `json:"label,omitempty"`
	Role     string         `json:"role"`
	Host     string         `json:"host"`
	Overlay  string         `json:"overlay"`
	Inbounds []ProbeInbound `json:"inbounds"`
}

// ProbePresetSet is the payload of GET /panel/mesh/probe-presets.
type ProbePresetSet struct {
	Nodes []ProbeNode `json:"nodes"`
}

// inboundSNI extracts the TLS server name a client has to send for the
// given inbound (reality first, then plain TLS).
func inboundSNI(inb *model.Inbound) string {
	var ss map[string]any
	if err := json.Unmarshal([]byte(inb.StreamSettings), &ss); err != nil {
		return ""
	}
	switch ss["security"] {
	case "reality":
		if rs, ok := ss["realitySettings"].(map[string]any); ok {
			if rsset, ok := rs["settings"].(map[string]any); ok {
				if s, ok := rsset["serverName"].(string); ok {
					return strings.TrimSpace(s)
				}
			}
		}
	case "tls":
		if ts, ok := ss["tlsSettings"].(map[string]any); ok {
			if s, ok := ts["serverName"].(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// MeshProbePresets inspects the panel database for every mesh node and
// returns the client-facing inbounds (port + TLS SNI) of each of them, so
// the operator can pick probe targets with switches instead of typing
// values by hand.
func MeshProbePresets(_ context.Context) (*ProbePresetSet, error) {
	out := &ProbePresetSet{Nodes: []ProbeNode{}}
	targets, err := meshPanelTargets()
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	db := database.GetDB()

	// inbound -> nodes it is published on, plus the published port/address.
	var mappings []model.InboundNodeMapping
	if err := db.Find(&mappings).Error; err != nil {
		return out, nil
	}
	type inboundRef struct {
		inboundID int
		port      int
		address   string
	}
	byNode := map[int][]inboundRef{}
	for _, mp := range mappings {
		ref := inboundRef{inboundID: mp.InboundId}
		if mp.PublishedPort > 0 {
			ref.port = mp.PublishedPort
		}
		ref.address = strings.TrimSpace(mp.PublishedAddress)
		byNode[mp.NodeId] = append(byNode[mp.NodeId], ref)
	}
	// count how many distinct nodes publish each inbound
	inboundNodes := map[int]map[int]int{}
	for _, mp := range mappings {
		if inboundNodes[mp.InboundId] == nil {
			inboundNodes[mp.InboundId] = map[int]int{}
		}
		inboundNodes[mp.InboundId][mp.NodeId] = mp.PublishedPort
	}
	// exit node ids: an inbound published on every exit is a shared check
	exitIDs := map[int]bool{}
	allExitsResolved := true
	for _, t := range targets {
		if t.Role == "exit" {
			if t.NodeID == 0 {
				allExitsResolved = false
			}
			exitIDs[t.NodeID] = true
		}
	}
	for _, t := range targets {
		pnNode := ProbeNode{Name: t.Name, Label: t.Label, Role: t.Role, Host: t.Host, Overlay: t.Overlay, Inbounds: []ProbeInbound{}}
		seen := map[string]bool{}
		for _, ref := range byNode[t.NodeID] {
			var inb model.Inbound
			if err := db.Model(&model.Inbound{}).Where("id = ?", ref.inboundID).First(&inb).Error; err != nil {
				continue
			}
			if !inb.Enable {
				continue
			}
			sni := inboundSNI(&inb)
			port := ref.port
			if port <= 0 {
				port = int(inb.Port)
			}
			if port <= 0 || port > 65535 {
				continue
			}
			key := fmt.Sprintf("%d|%s", port, sni)
			if seen[key] {
				continue
			}
			seen[key] = true
			universal := allExitsResolved && len(exitIDs) > 0
			for id := range exitIDs {
				published, ok := inboundNodes[inb.Id][id]
				if published == 0 {
					published = inb.Port
				}
				if !ok || published != port {
					universal = false
					break
				}
			}
			pnNode.Inbounds = append(pnNode.Inbounds, ProbeInbound{
				ID:        inb.Id,
				Port:      port,
				SNI:       sni,
				Protocol:  string(inb.Protocol),
				Remark:    inb.Remark,
				Address:   ref.address,
				Universal: universal,
				Probeable: sni != "",
			})
		}
		sort.Slice(pnNode.Inbounds, func(i, j int) bool {
			if pnNode.Inbounds[i].Port != pnNode.Inbounds[j].Port {
				return pnNode.Inbounds[i].Port < pnNode.Inbounds[j].Port
			}
			return pnNode.Inbounds[i].SNI < pnNode.Inbounds[j].SNI
		})
		out.Nodes = append(out.Nodes, pnNode)
	}
	return out, nil
}

// MeshInboundRequest describes the bulk "create one inbound for the mesh
// nodes" action: one inbound, published on every selected mesh node, with
// the port and SNI the clients use.
type MeshInboundRequest struct {
	Port     int      `json:"port"`
	SNI      string   `json:"sni"`
	Protocol string   `json:"protocol"`
	Security string   `json:"security"`
	Remark   string   `json:"remark"`
	Nodes    []string `json:"nodes"`
	AddProbe bool     `json:"add_probe"`
}

// MeshInboundResult reports what the bulk creation did.
type MeshInboundResult struct {
	InboundID int                `json:"inboundId"`
	Tag       string             `json:"tag"`
	Port      int                `json:"port"`
	SNI       string             `json:"sni"`
	Protocol  string             `json:"protocol"`
	Security  string             `json:"security"`
	Client    string             `json:"client"`
	Nodes     []string           `json:"nodes"`
	Probes    []mesh.ProbeTarget `json:"probes,omitempty"`
}

// meshPanelTarget is a mesh node together with the panel node it runs on.
type meshPanelTarget struct {
	Name    string
	Label   string
	Role    string
	Host    string
	Overlay string
	NodeID  int
}

// meshPanelTargets resolves every enrolled mesh node to its panel node.
func meshPanelTargets() ([]meshPanelTarget, error) {
	out := []meshPanelTarget{}
	b, e := os.ReadFile(filepath.Join(meshDirectory(), "enrolled.json"))
	if e != nil {
		return out, e
	}
	var enrolled map[string]enrolledEntry
	if e = json.Unmarshal(b, &enrolled); e != nil {
		return out, e
	}
	var nodes []model.Node
	if e := database.GetDB().Select("id", "address", "name").Find(&nodes).Error; e != nil {
		return nil, e
	}
	names := make([]string, 0, len(enrolled))
	for name := range enrolled {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		en := enrolled[name]
		t := meshPanelTarget{Name: name, Role: en.Role, Host: en.Host, Overlay: en.Overlay}
		if node := resolveMeshPanelNode(en, nodes); node != nil {
			t.NodeID, t.Label = node.Id, node.Name
		}
		out = append(out, t)
	}
	return out, nil
}

// Modern enrollment records identify the panel resource even after an IP change.
func resolveMeshPanelNode(en enrolledEntry, nodes []model.Node) *model.Node {
	var match *model.Node
	for i := range nodes {
		n := &nodes[i]
		if en.Node != "" {
			if en.Node == fmt.Sprintf("node-%d", n.Id) {
				return n
			}
			continue
		}
		if en.Host != "" && strings.EqualFold(hostNodeAddress(n.Address), en.Host) {
			if match != nil {
				return nil
			}
			match = n
		}
	}
	return match
}

// MeshCreateInbound creates one inbound and publishes it on the selected
// mesh nodes in a single step: the inbound is bound to every node, the
// placement hosts appear automatically, and (optionally) a TLS probe target
// is registered for every node.
func MeshCreateInbound(_ context.Context, req MeshInboundRequest) (_ *MeshInboundResult, err error) {
	meshOperationsMu.Lock()
	defer meshOperationsMu.Unlock()
	if !meshMulti() {
		return nil, errors.New("mesh доступен только в multi-node режиме")
	}
	if req.Port < 1 || req.Port > 65535 {
		return nil, errors.New("неверный порт")
	}
	sni := strings.TrimSpace(req.SNI)
	if sni == "" || !meshDNS.MatchString(sni) {
		return nil, errors.New("SNI должен быть именем хоста")
	}
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	if protocol == "" {
		protocol = "vless"
	}
	if protocol != "vless" && protocol != "trojan" {
		return nil, errors.New("поддерживаются только протоколы vless и trojan")
	}
	security := strings.ToLower(strings.TrimSpace(req.Security))
	if security == "" {
		security = "reality"
	}
	if security != "reality" && security != "tls" {
		return nil, errors.New("поддерживаются только reality и tls")
	}

	targets, e := meshPanelTargets()
	if e != nil {
		return nil, e
	}
	want := map[string]bool{}
	for _, n := range req.Nodes {
		if n != "" {
			want[n] = true
		}
	}
	selected := []meshPanelTarget{}
	for _, t := range targets {
		if t.NodeID == 0 {
			if want[t.Name] || (len(want) == 0 && t.Role == "exit") {
				return nil, fmt.Errorf("не удалось определить ноду панели для %s", t.Name)
			}
			continue
		}
		if len(want) > 0 && !want[t.Name] {
			continue
		}
		selected = append(selected, t)
	}
	if len(want) > 0 && len(selected) != len(want) {
		return nil, errors.New("выбрана неизвестная нода mesh")
	}
	if len(selected) == 0 {
		return nil, errors.New("нет нод mesh для публикации")
	}

	stream := map[string]any{
		"network":  "tcp",
		"security": security,
		"tcpSettings": map[string]any{
			"acceptProxyProtocol": false,
			"header":              map[string]any{"type": "none"},
		},
	}
	switch security {
	case "reality":
		reality, err := newRealitySettings(sni)
		if err != nil {
			return nil, err
		}
		stream["realitySettings"] = reality
	case "tls":
		cert, ce := GenerateSelfSignedServerTLS(SelfSignedTLSParams{
			CommonName: sni, DNSNames: []string{sni}, ValidityDays: 365,
		})
		if ce != nil {
			return nil, errors.New("не удалось создать сертификат: " + ce.Error())
		}
		stream["tlsSettings"] = map[string]any{
			"serverName":               sni,
			"alpn":                     []string{"h2", "http/1.1"},
			"minVersion":               "1.2",
			"cipherSuites":             "",
			"preferServerCipherSuites": false,
			"certificates": []any{map[string]any{
				"certificate": []string{cert.CertPEM},
				"key":         []string{cert.KeyPEM},
			}},
		}
	}
	streamJSON, e := json.Marshal(stream)
	if e != nil {
		return nil, e
	}

	settings := map[string]any{"clients": []any{}}
	if protocol == "vless" {
		settings["decryption"] = "none"
		settings["encryption"] = "none"
	}
	settingsJSON, e := json.Marshal(settings)
	if e != nil {
		return nil, e
	}

	remark := strings.TrimSpace(req.Remark)
	if remark == "" {
		remark = "Mesh " + sni
	}
	inbound := &model.Inbound{
		UserId:         1,
		Remark:         remark,
		Enable:         true,
		Port:           req.Port,
		Protocol:       model.Protocol(protocol),
		Settings:       string(settingsJSON),
		StreamSettings: string(streamJSON),
		Sniffing:       "{\"enabled\":true,\"destOverride\":[\"http\",\"tls\",\"quic\"],\"routeOnly\":false}",
	}
	inboundSvc := &InboundService{}
	inb, _, e := inboundSvc.AddInbound(inbound)
	if e != nil {
		return nil, e
	}

	// one client so the new endpoint is usable right away
	clientName := fmt.Sprintf("mesh-%d-%d", req.Port, inb.Id)
	entity := &model.ClientEntity{
		UserId:     1,
		Name:       clientName,
		Enable:     true,
		TotalGB:    0,
		ExpiryTime: 0,
		InboundIds: []int{inb.Id},
	}
	clientSvc := ClientService{}
	defer func() {
		if err == nil {
			return
		}
		if entity.Id != 0 {
			_, cleanup := clientSvc.DeleteClient(1, entity.Id)
			err = errors.Join(err, cleanup)
		}
		_, cleanup := inboundSvc.DelInbound(inb.Id)
		err = errors.Join(err, cleanup)
	}()
	if protocol == "trojan" {
		pw := make([]byte, 16)
		if _, e = rand.Read(pw); e == nil {
			entity.Password = hex.EncodeToString(pw)
		}
	}
	if _, e = clientSvc.AddClient(1, entity); e != nil {
		return nil, fmt.Errorf("ошибка создания клиента: %w", e)
	}

	// publish on every selected node
	nodeIds := make([]int, 0, len(selected))
	names := make([]string, 0, len(selected))
	for _, t := range selected {
		nodeIds = append(nodeIds, t.NodeID)
		names = append(names, t.Name)
	}
	nodeSvc := &NodeService{}
	if e = nodeSvc.AssignInboundToNodes(inb.Id, nodeIds); e != nil {
		return nil, e
	}
	// push the new inbound to the workers
	(&XrayService{}).SyncWorkerXrayForInboundsAsync([]int{inb.Id})

	res := &MeshInboundResult{
		InboundID: inb.Id,
		Tag:       inb.Tag,
		Port:      req.Port,
		SNI:       sni,
		Protocol:  protocol,
		Security:  security,
		Client:    clientName,
		Nodes:     names,
	}

	if req.AddProbe {
		cfg, ce := MeshConfig()
		if ce != nil {
			return res, ce
		}
		added := []mesh.ProbeTarget{}
		// a connection that is published on every exit node is checked once
		// for the whole mesh, not once per node
		exitNames := map[string]bool{}
		exitCount := 0
		for _, t := range targets {
			if t.Role == "exit" {
				exitCount++
				exitNames[t.Name] = true
			}
		}
		selectedExit := 0
		for _, t := range selected {
			if exitNames[t.Name] {
				selectedExit++
			}
		}
		universal := exitCount > 0 && selectedExit == exitCount
		targets := []mesh.ProbeTarget{}
		if universal {
			targets = append(targets, mesh.ProbeTarget{Node: "", Port: req.Port, SNI: sni})
		} else {
			for _, t := range selected {
				if t.Role != "exit" {
					continue
				}
				targets = append(targets, mesh.ProbeTarget{Node: t.Name, Port: req.Port, SNI: sni})
			}
		}
		for _, target := range targets {
			dup := false
			for _, p := range cfg.Probes {
				if p.Node == target.Node && p.Port == target.Port && p.SNI == target.SNI {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			cfg.Probes = append(cfg.Probes, target)
			added = append(added, target)
		}
		if len(added) > 0 {
			if se := saveMeshConfigLocked(cfg); se != nil {
				return res, se
			}
			res.Probes = added
		}
	}
	return res, nil
}

var meshMu sync.Mutex
var meshRuntime *mesh.Runtime
var meshStateMu sync.Mutex
var meshOperationsMu sync.Mutex
var meshDNS = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func meshDirectory() string {
	if p := os.Getenv("XUI_MESH_STATE_DIR"); p != "" {
		return p
	}
	return "/etc/x-ui/mesh"
}
func meshMulti() bool { v, e := (&SettingService{}).GetMultiNodeMode(); return e == nil && v }
func StartMesh(ctx context.Context) {
	meshMu.Lock()
	defer meshMu.Unlock()
	if meshRuntime != nil {
		meshRuntime.Stop()
	}
	meshRuntime = &mesh.Runtime{Dir: meshDirectory(), Gate: meshMulti, Bridge: meshBridge}
	meshRuntime.Start(ctx)
}
func StopMesh() {
	meshMu.Lock()
	defer meshMu.Unlock()
	if meshRuntime != nil {
		meshRuntime.Stop()
		meshRuntime = nil
	}
}
func getMeshRuntime() *mesh.Runtime { meshMu.Lock(); defer meshMu.Unlock(); return meshRuntime }
func MeshConfig() (MeshSettings, error) {
	var c MeshSettings
	c.Interval = 30
	c.ProbePorts = []int{}
	c.MTU = protocol.MTUDefault
	b, e := os.ReadFile(filepath.Join(meshDirectory(), "settings.json"))
	if errors.Is(e, os.ErrNotExist) {
		return c, nil
	}
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	// settings.json written before the MTU settings carries no MTU.
	c.MTU = protocol.ClampMTU(c.MTU)
	return c, nil
}
func ValidateMeshSettings(c MeshSettings) error {
	if c.Interval < 15 || c.Interval > 300 {
		return errors.New("интервал должен быть от 15 до 300 секунд")
	}
	if c.SNI != "" && !meshDNS.MatchString(c.SNI) {
		return errors.New("SNI должен быть именем хоста")
	}
	if c.RelayAddress != "" && net.ParseIP(c.RelayAddress) == nil && !meshDNS.MatchString(c.RelayAddress) {
		return errors.New("адрес релея должен быть IP или именем хоста без URL/порта")
	}
	if (c.MTUSet || c.MTU != 0) && !protocol.ValidMTU(c.MTU) {
		return errors.New("MTU WireGuard должен быть от 1280 до 1420")
	}
	if len(c.ProbePorts) > 8 {
		return errors.New("не больше восьми портов для проверок")
	}
	seen := map[int]bool{}
	for _, p := range c.ProbePorts {
		if p < 1 || p > 65535 || seen[p] {
			return errors.New("неверный или повторяющийся порт проверки")
		}
		seen[p] = true
	}
	if len(c.ProbePorts) > 0 && c.SNI == "" {
		return errors.New("для TLS-проверок укажите SNI")
	}
	for _, p := range c.Probes {
		if p.Port < 1 || p.Port > 65535 {
			return errors.New("неверный порт проверки")
		}
		if p.SNI == "" {
			return errors.New("для TLS-проверки укажите SNI")
		}
	}
	if c.BalancerUUID != "" {
		if _, e := meshID(c.BalancerUUID, "pool-"); e != nil {
			return e
		}
	}
	return nil
}
func SaveMeshConfig(c MeshSettings) error {
	meshOperationsMu.Lock()
	defer meshOperationsMu.Unlock()
	return saveMeshConfigLocked(c)
}

func saveMeshConfigLocked(c MeshSettings) error {
	if c.ProbePorts == nil {
		c.ProbePorts = []int{}
	}
	if !meshMulti() {
		return errors.New("mesh доступен только в multi-node режиме")
	}
	// Do not change relay destinations underneath a durable in-flight/saved restore plan.
	old, e := MeshConfig()
	if e != nil {
		return e
	}
	// A request that predates the MTU settings omits both fields: keep the
	// stored values instead of resetting every link to 1280. A field that is
	// present must be valid; nothing is clamped silently.
	if !c.MTUSet && c.MTU == 0 {
		c.MTU = old.MTU
	}
	if !c.MTUAutoSet && !c.MTUAuto {
		c.MTUAuto = old.MTUAuto
	}
	if !protocol.ValidMTU(c.MTU) {
		return errors.New("MTU WireGuard должен быть от 1280 до 1420")
	}
	if e := ValidateMeshSettings(c); e != nil {
		return e
	}
	// The stock web UI does not know about per-node probes yet; a save from it
	// must not wipe profiles configured through the API.
	if c.Probes == nil {
		c.Probes = old.Probes
	}
	if old.Enabled {
		r := getMeshRuntime()
		if r == nil {
			return errors.New("контроллер недоступен: проверьте состояние релеев перед изменением")
		}
		b, e := r.Call(context.Background(), "status", nil)
		if e != nil {
			return e
		}
		var s struct {
			Busy   bool `json:"busy"`
			Relays map[string]struct {
				On      bool `json:"on"`
				Pending bool `json:"pending"`
			} `json:"relays"`
		}
		if e = json.Unmarshal(b, &s); e != nil {
			return e
		}
		if s.Busy {
			return errors.New("дождитесь завершения текущей операции")
		}
		for _, v := range s.Relays {
			if (old.RelayAddress != c.RelayAddress || !c.Enabled) && (v.On || v.Pending) {
				return errors.New("сначала переведите релеи в прямой режим и дождитесь восстановления хостов")
			}
		}
	}
	if e = mesh.AtomicJSON(filepath.Join(meshDirectory(), "settings.json"), c); e != nil {
		return e
	}
	if r := getMeshRuntime(); r != nil {
		r.RequestRestart()
	}
	return nil
}

// StartMeshOwner owns exactly one native controller throughout a web server lifetime, including settings changes.
// The runtime observes its own context. An old server's cancellation must never
// stop a newer server's controller through the global owner pointer.
func StartMeshOwner(ctx context.Context) { StartMesh(ctx) }
func MeshAction(ctx context.Context, action string, body json.RawMessage) (any, error) {
	if action != "status" {
		meshOperationsMu.Lock()
		defer meshOperationsMu.Unlock()
	}
	if !meshMulti() {
		return nil, errors.New("mesh недоступен в одиночном режиме")
	}
	if action == "status" {
		c, e := MeshConfig()
		if e != nil {
			return nil, e
		}
		r := getMeshRuntime()
		out := map[string]any{"settings": c, "running": false}
		if r == nil || !c.Enabled {
			return out, nil
		}
		for k, v := range r.State() {
			out[k] = v
		}
		data, e := r.Call(ctx, "status", nil)
		if e != nil {
			out["error"] = e.Error()
			return out, nil
		}
		var status map[string]any
		if json.Unmarshal(data, &status) == nil {
			// Keep the typed MeshSettings read from disk. The controller's
			// previous snapshot can outlive a settings write during restart.
			delete(status, "settings")
			for k, v := range status {
				out[k] = v
			}
		}
		return out, nil
	}
	r := getMeshRuntime()
	if r == nil {
		return nil, errors.New("контроллер mesh недоступен")
	}
	return r.Call(ctx, action, body)
}
func meshID(s, prefix string) (int, error) {
	if !strings.HasPrefix(s, prefix) {
		return 0, errors.New("invalid mesh object ID")
	}
	i, e := strconv.Atoi(strings.TrimPrefix(s, prefix))
	if e != nil || i <= 0 {
		return 0, errors.New("invalid mesh object ID")
	}
	return i, nil
}
func meshNodeURL(address, newIP string) (string, error) {
	u, e := url.Parse(address)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("invalid node URL")
	}
	if p := u.Port(); p != "" {
		u.Host = net.JoinHostPort(newIP, p)
	} else {
		u.Host = newIP
	}
	return u.String(), nil
}

type meshHost struct {
	UUID    string `json:"uuid"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	RawPort int    `json:"raw_port"`
	// InboundPort is the port of the inbound the host belongs to. A host
	// that does not set a port itself follows the port of its inbound.
	InboundPort     int      `json:"inbound_port"`
	InboundID       int      `json:"inbound_id,omitempty"`
	SubscriptionSNI string   `json:"subscription_sni,omitempty"`
	Customized      bool     `json:"customized"`
	Nodes           []string `json:"nodes"`
	Enabled         bool     `json:"enabled"`
	Eligible        bool     `json:"mesh_eligible"`
	// UDP: the inbound is carried over UDP/QUIC datagrams (the mesh relay
	// MTU warning depends on it).
	UDP bool `json:"udp,omitempty"`
}

func meshHosts(db *gorm.DB) ([]meshHost, error) {
	var hosts []model.Host
	if e := db.Where("kind = ? AND node_id IS NOT NULL AND inbound_id IS NOT NULL", model.HostKindPlacement).Find(&hosts).Error; e != nil {
		return nil, e
	}
	// A placement host fronted by nginx on 443 (inbound listens on an
	// internal port) is eligible only through its own inbound binding: the
	// mapping publishes the front port on that node. Other inbounds sharing
	// the same port must not make an unrelated host eligible.
	var rows []struct {
		InboundId     int
		NodeId        int
		Port          int
		PublishedPort int
	}
	if e := db.Table("inbounds i").
		Select("i.id AS inbound_id, m.node_id AS node_id, i.port AS port, m.published_port AS published_port").
		Joins("JOIN inbound_node_mappings m ON m.inbound_id = i.id").
		Where("i.enable = ?", true).
		Scan(&rows).Error; e != nil {
		return nil, e
	}
	ownPublished := map[[2]int]int{}
	for _, r := range rows {
		ownPublished[[2]int{r.InboundId, r.NodeId}] = r.PublishedPort
	}
	// Load every inbound referenced by the hosts in one query: this runs in
	// the controller cycle (mesh "hosts" bridge), so per-host lookups here are
	// an N+1 that grows with the number of placement hosts.
	inboundIDs := make([]int, 0, len(hosts))
	seenInbound := map[int]bool{}
	for _, h := range hosts {
		if h.InboundId != nil && !seenInbound[*h.InboundId] {
			seenInbound[*h.InboundId] = true
			inboundIDs = append(inboundIDs, *h.InboundId)
		}
	}
	inbounds := map[int]model.Inbound{}
	if len(inboundIDs) > 0 {
		var list []model.Inbound
		if e := db.Where("id IN ?", inboundIDs).Find(&list).Error; e != nil {
			return nil, e
		}
		for _, ib := range list {
			inbounds[ib.Id] = ib
		}
	}
	out := []meshHost{}
	for _, h := range hosts {
		ib, ok := inbounds[*h.InboundId]
		if !ok {
			return nil, gorm.ErrRecordNotFound
		}
		port := h.Port
		if port == 0 {
			port = ib.Port
		}
		eligible := h.Port == 0 || h.Port == ib.Port
		if !eligible && h.Port > 0 && h.NodeId != nil {
			eligible = ownPublished[[2]int{ib.Id, *h.NodeId}] == h.Port
		}
		out = append(out, meshHost{
			UUID:            fmt.Sprint("host-", h.Id),
			Address:         h.Address,
			Port:            port,
			RawPort:         h.Port,
			InboundPort:     ib.Port,
			InboundID:       ib.Id,
			SubscriptionSNI: h.SubscriptionSNI,
			Customized:      h.Customized,
			Nodes:           []string{fmt.Sprint("node-", *h.NodeId)},
			Enabled:         h.Enable,
			Eligible:        eligible,
			UDP:             PoolTransport(ib.Protocol, ib.StreamSettings) == spec.ProtoUDP,
		})
	}
	return out, nil
}

// meshAgentFailure maps a non-200 mesh agent response to an error. Only the
// participant's 422 "unknown mesh operation" reply is the compatibility
// sentinel; proxy/HTTP errors (404, 502, ...) stay ordinary delivery errors.
func meshAgentFailure(status int, data []byte) error {
	var failure struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(data, &failure)
	if status == http.StatusUnprocessableEntity && failure.Error == protocol.ErrUnknownOperation.Error() {
		return protocol.ErrUnknownOperation
	}
	if failure.Error != "" {
		return errors.New(failure.Error)
	}
	return fmt.Errorf("mesh API HTTP %d; update the participant image", status)
}

func meshBridge(ctx context.Context, action string, body json.RawMessage) (any, error) {
	if !meshMulti() {
		return nil, errors.New("multi-node mode is disabled")
	}
	db := database.GetDB().WithContext(ctx)
	switch action {
	case "nodes":
		var nodes []model.Node
		if e := db.Order("id").Find(&nodes).Error; e != nil {
			return nil, e
		}
		out := []map[string]any{}
		for _, n := range nodes {
			out = append(out, map[string]any{"uuid": fmt.Sprint("node-", n.Id), "name": fmt.Sprint("node-", n.Id), "displayName": n.Name, "address": hostNodeAddress(n.Address), "enabled": n.Enable})
		}
		var balancers []model.Balancer
		if e := db.Order("id").Find(&balancers).Error; e != nil {
			return nil, e
		}
		for _, b := range balancers {
			// Mesh inventory keeps the primary (IPv4) API address: embedded enrollment
			// rejects IPv6 (mesh/embedded.go); the ip_version preference only affects
			// panel-to-agent requests (balancerAgentBaseURL).
			out = append(out, map[string]any{"uuid": fmt.Sprint("balancer-", b.Id), "name": fmt.Sprint("balancer-", b.Id), "displayName": b.Name, "address": hostNodeAddress(b.ApiAddress), "enabled": b.Enable})
		}
		return out, nil
	case "mesh-agent":
		var q struct {
			UUID      string          `json:"uuid"`
			Operation string          `json:"operation"`
			Data      json.RawMessage `json:"data"`
		}
		if e := json.Unmarshal(body, &q); e != nil {
			return nil, e
		}
		address := ""
		var authNode model.Node
		if strings.HasPrefix(q.UUID, "balancer-") {
			id, e := meshID(q.UUID, "balancer-")
			if e != nil {
				return nil, e
			}
			var b model.Balancer
			if e = db.First(&b, id).Error; e != nil {
				return nil, e
			}
			address = balancerAgentBaseURL(&b)
		} else {
			id, e := meshID(q.UUID, "node-")
			if e != nil {
				return nil, e
			}
			if e = db.First(&authNode, id).Error; e != nil {
				return nil, e
			}
			address = nodeRequestBaseURL(&authNode)
		}
		payload, _ := json.Marshal(map[string]any{"operation": q.Operation, "data": q.Data})
		req, e := http.NewRequestWithContext(ctx, "POST", address+"/api/v1/mesh", bytes.NewReader(payload))
		if e != nil {
			return nil, e
		}
		if e = (&NodeService{}).setNodeAuthHeader(&authNode, req); e != nil {
			return nil, e
		}
		req.Header.Set("Content-Type", "application/json")
		client, e := (&NodeService{}).createHTTPClient(&authNode, 90*time.Second)
		if e != nil {
			return nil, e
		}
		defer client.CloseIdleConnections()
		resp, e := client.Do(req)
		if e != nil {
			return nil, errors.New("mesh API unavailable; check participant image and API connectivity")
		}
		defer resp.Body.Close()
		data, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if e != nil {
			return nil, e
		}
		if resp.StatusCode != 200 {
			return nil, meshAgentFailure(resp.StatusCode, data)
		}
		if !json.Valid(data) {
			return nil, errors.New("invalid mesh API response")
		}
		return json.RawMessage(data), nil
	case "hosts":
		return meshHosts(db)
	case "ports":
		var q struct {
			IDs []int `json:"ids"`
		}
		if err := json.Unmarshal(body, &q); err != nil {
			return nil, err
		}
		if len(q.IDs) == 0 {
			return []int{}, nil
		}
		// Union of inbound listen ports and published front ports: a host
		// fronted on 443 is reachable through the published binding even
		// when the inbound itself listens on an internal port.
		var listen, published []int
		if e := db.Table("inbounds i").Joins("JOIN inbound_node_mappings m ON m.inbound_id = i.id").Where("i.enable = ? AND m.node_id IN ?", true, q.IDs).Pluck("i.port", &listen).Error; e != nil {
			return nil, e
		}
		if e := db.Table("inbounds i").Joins("JOIN inbound_node_mappings m ON m.inbound_id = i.id").Where("i.enable = ? AND m.node_id IN ? AND m.published_port > 0", true, q.IDs).Pluck("m.published_port", &published).Error; e != nil {
			return nil, e
		}
		set := map[int]bool{}
		for _, p := range listen {
			if p > 0 {
				set[p] = true
			}
		}
		for _, p := range published {
			if p > 0 {
				set[p] = true
			}
		}
		ports := make([]int, 0, len(set))
		for p := range set {
			ports = append(ports, p)
		}
		sort.Ints(ports)
		return ports, nil
	case "node-ip":
		var q struct {
			UUID    string `json:"uuid"`
			Old     string `json:"oldAddress"`
			Address string `json:"address"`
		}
		if e := json.Unmarshal(body, &q); e != nil {
			return nil, e
		}
		if strings.HasPrefix(q.UUID, "balancer-") {
			id, e := meshID(q.UUID, "balancer-")
			if e != nil {
				return nil, e
			}
			ip := net.ParseIP(q.Address)
			if ip == nil || !ip.IsGlobalUnicast() || ip.IsLoopback() {
				return nil, errors.New("invalid new balancer IP")
			}
			e = db.Transaction(func(tx *gorm.DB) error {
				var b model.Balancer
				if e := tx.First(&b, id).Error; e != nil {
					return e
				}
				if !b.Enable {
					return errors.New("balancer disabled")
				}
				current := hostNodeAddress(b.ApiAddress)
				if current != q.Old && current != q.Address {
					return errors.New("balancer API address changed manually")
				}
				if current == q.Address {
					return nil
				}
				address, e := meshNodeURL(b.ApiAddress, q.Address)
				if e != nil {
					return e
				}
				// The address changed outside Update(): invalidate the saved IP probe in
				// the same write so the panel never shows a check of the previous target.
				updates := map[string]any{"api_address": address, "ip_check": ""}
				if b.Address == q.Old {
					updates["address"] = q.Address
				}
				result := tx.Model(&model.Balancer{}).Where("id=? AND api_address=?", id, b.ApiAddress).Updates(updates)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return errors.New("balancer address changed concurrently")
				}
				return nil
			})
			return map[string]bool{"ok": e == nil}, e
		}
		id, e := meshID(q.UUID, "node-")
		if e != nil {
			return nil, e
		}
		ip := net.ParseIP(q.Address)
		if ip == nil || !ip.IsGlobalUnicast() || ip.IsLoopback() {
			return nil, errors.New("invalid new node IP")
		}
		e = db.Transaction(func(tx *gorm.DB) error {
			var n model.Node
			if e := tx.First(&n, id).Error; e != nil {
				return e
			}
			if !n.Enable {
				return errors.New("node is disabled")
			}
			current := hostNodeAddress(n.Address)
			if current != q.Old && current != q.Address {
				return errors.New("адрес ноды изменён вручную; автоматическая перезапись отклонена")
			}
			if current == q.Old {
				address, e := meshNodeURL(n.Address, q.Address)
				if e != nil {
					return e
				}
				// The address changed outside UpdateNode(): clear the saved IP probe in the
				// same write so a check of the previous target cannot be shown for the new one.
				result := tx.Model(&model.Node{}).Where("id = ? AND address = ?", id, n.Address).
					Updates(map[string]any{"address": address, "ip_check": ""})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return errors.New("node address changed concurrently")
				}
			}
			if e := tx.Model(&model.Host{}).Where("node_id = ? AND kind = ? AND address = ?", id, model.HostKindPlacement, q.Old).Update("address", q.Address).Error; e != nil {
				return e
			}
			return tx.Model(&model.InboundNodeMapping{}).Where("node_id = ? AND published_address = ?", id, q.Old).Update("published_address", q.Address).Error
		})
		if e != nil {
			return nil, e
		}
		TriggerHostSync()
		return map[string]bool{"ok": true}, nil
	case "host-patch":
		var q struct {
			UUID               string `json:"uuid"`
			Address            string `json:"address"`
			Port               int    `json:"port"`
			ExpectedAddress    string `json:"expectedAddress"`
			ExpectedPort       int    `json:"expectedPort"`
			Restore            bool   `json:"restore"`
			OriginalPort       int    `json:"originalPort"`
			OriginalCustomized bool   `json:"originalCustomized"`
			ManageSni          bool   `json:"manageSni"`
			SNI                string `json:"sni"`
			ExpectedSni        string `json:"expectedSni"`
		}
		if e := json.Unmarshal(body, &q); e != nil {
			return nil, e
		}
		id, e := meshID(q.UUID, "host-")
		if e != nil {
			return nil, e
		}
		if q.Port < 1 || q.Port > 65535 || q.Address == "" {
			return nil, errors.New("invalid relay host")
		}
		e = db.Transaction(func(tx *gorm.DB) error {
			var h model.Host
			if e := tx.First(&h, id).Error; e != nil {
				return e
			}
			if h.Kind != model.HostKindPlacement || h.NodeId == nil || h.InboundId == nil {
				return errors.New("mesh may only change node placement hosts")
			}
			var ib model.Inbound
			if e := tx.First(&ib, *h.InboundId).Error; e != nil {
				return e
			}
			port := h.Port
			if port == 0 {
				port = ib.Port
			}
			if h.Address != q.ExpectedAddress || port != q.ExpectedPort {
				return errors.New("хост изменён вне операции mesh; восстановление остановлено")
			}
			if q.ManageSni && h.SubscriptionSNI != q.ExpectedSni {
				return errors.New("SNI хоста изменён вне операции mesh; восстановление остановлено")
			}
			targetPort := q.Port
			custom := true
			if q.Restore {
				targetPort = q.OriginalPort
				custom = q.OriginalCustomized
			}
			updates := map[string]any{"address": q.Address, "port": targetPort, "customized": custom}
			where := "id = ? AND address = ? AND port = ? AND customized = ?"
			args := []any{id, h.Address, h.Port, h.Customized}
			if q.ManageSni {
				updates["subscription_sni"] = q.SNI
				where += " AND COALESCE(subscription_sni, '') = ?"
				args = append(args, q.ExpectedSni)
			}
			res := tx.Model(&model.Host{}).Where(where, args...).Updates(updates)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errors.New("host changed concurrently")
			}
			return nil
		})
		return map[string]bool{"ok": e == nil}, e
	case "balancer", "balancer-patch":
		return meshBalancerBridge(action, body)
	}
	return nil, errors.New("unknown embedded mesh callback")
}

func meshPoolDisabled() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	c, e := MeshConfig()
	if e != nil || !c.Enabled || !meshMulti() {
		return out
	}
	b, e := os.ReadFile(filepath.Join(meshDirectory(), "balancer.json"))
	if e == nil {
		_ = json.Unmarshal(b, &out)
	}
	if cfg, e := MeshConfig(); e == nil {
		return map[string]map[string]bool{cfg.BalancerUUID: out[cfg.BalancerUUID]}
	}
	return map[string]map[string]bool{}
}
func meshBalancerBridge(action string, body json.RawMessage) (any, error) {
	meshStateMu.Lock()
	defer meshStateMu.Unlock()
	var q struct {
		UUID     string          `json:"uuid"`
		Disabled map[string]bool `json:"disabled"`
		Expected map[string]bool `json:"expected"`
	}
	if e := json.Unmarshal(body, &q); e != nil {
		return nil, e
	}
	id, e := meshID(q.UUID, "pool-")
	if e != nil {
		return nil, e
	}
	cfg, e := MeshConfig()
	if e != nil {
		return nil, e
	}
	if cfg.BalancerUUID != q.UUID {
		return nil, errors.New("mesh may only manage the explicitly selected pool")
	}
	var pool model.BalancerPool
	if e = database.GetDB().First(&pool, id).Error; e != nil {
		return nil, e
	}
	b, e := (&BalancerService{}).Get(pool.BalancerId)
	if e != nil {
		return nil, e
	}
	if !b.Enable || !pool.Enable {
		return nil, errors.New("selected balancer/pool is disabled")
	}
	members, e := (&BalancerService{}).effectiveMembers(&pool, &NodeService{})
	if e != nil {
		return nil, e
	}
	disabled := meshPoolDisabled()
	state := disabled[q.UUID]
	if state == nil {
		state = map[string]bool{}
		disabled[q.UUID] = state
	}
	live := map[string]bool{}
	nodes := []map[string]any{}
	for _, m := range members {
		if !m.Enable || m.NodeStatus == "disabled" {
			continue
		}
		name := fmt.Sprint("node-", m.NodeId)
		live[name] = state[name]
		nodes = append(nodes, map[string]any{"nodeName": name, "nodeUuid": name, "isDisabled": state[name], "weight": m.Weight})
	}
	if action == "balancer" {
		return map[string]any{"uuid": q.UUID, "name": b.Name, "nodes": nodes}, nil
	}
	for n := range q.Disabled {
		if _, ok := live[n]; !ok {
			return nil, errors.New("node is not an enabled member of the selected pool")
		}
		if live[n] != q.Expected[n] {
			return nil, errors.New("mesh pool state changed concurrently")
		}
	}
	for n, v := range q.Disabled {
		state[n] = v
	}
	if e = mesh.AtomicJSON(filepath.Join(meshDirectory(), "balancer.json"), disabled); e != nil {
		return nil, e
	}
	// Applying is deliberately retried even after the desired state was stored on a previous attempt.
	if e = (&BalancerService{}).Apply(pool.BalancerId); e != nil {
		return nil, errors.New("состояние пула сохранено; применение на балансировщике не подтверждено")
	}
	return map[string]bool{"ok": true}, nil
}

// MeshNodeHost exposes only the registered node hostname for confirmed SSH enrollment.
func MeshNodeHost(address string) string { return hostNodeAddress(address) }

// Mesh addresses affect only an explicitly enrolled balancer and enrolled workers.
// Explicit member address overrides always win in buildSpecFor.
func meshAddressesForBalancer(id int) map[int]string {
	out := map[int]string{}
	r := getMeshRuntime()
	if r == nil {
		return out
	}
	raw, e := r.Call(context.Background(), "status", nil)
	if e != nil {
		return out
	}
	var view struct {
		Enrolled map[string]struct {
			Overlay string `json:"overlay"`
			Node    string `json:"rw_node"`
		} `json:"enrolled"`
	}
	if json.Unmarshal(raw, &view) != nil {
		return out
	}
	if _, ok := view.Enrolled[fmt.Sprint("b", id)]; !ok {
		return out
	}
	for _, n := range view.Enrolled {
		nodeID, e := meshID(n.Node, "node-")
		if e == nil && net.ParseIP(n.Overlay) != nil {
			out[nodeID] = n.Overlay
		}
	}
	return out
}

// Keep management metadata until explicit mesh removal. Disabling an ordinary
// worker does not disable its independently assigned mesh/etcd role.
func meshDeletionGuard(uuid string) error {
	raw, e := os.ReadFile(filepath.Join(meshDirectory(), "enrolled.json"))
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return errors.New("cannot check mesh enrollment before deletion")
	}
	var enrolled map[string]mesh.Enrolled
	if json.Unmarshal(raw, &enrolled) != nil {
		return errors.New("repair mesh enrollment state before deleting participants")
	}
	for _, d := range enrolled {
		if d.Node == uuid {
			return errors.New("сначала выведите участника из mesh, сохранив кворум etcd")
		}
	}
	return nil
}
