package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"h-ui/dao"
	"h-ui/model/bo"
	"h-ui/model/constant"
	"h-ui/model/entity"
)

func TestSubscriptionSourceLifecycle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HUI_DATA", dir+string(os.PathSeparator))
	if err := os.Mkdir(filepath.Join(dir, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := dao.InitSql(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dao.CloseSqliteDB() })
	listen := "[::]:443"
	if err := SetHysteria2Config(bo.Hysteria2ServerConfig{Listen: &listen}); err != nil {
		t.Fatal(err)
	}
	createAccount := func(username string) entity.Account {
		t.Helper()
		if err := SaveAccount(entity.Account{Username: &username}); err != nil {
			t.Fatal(err)
		}
		account, err := dao.GetAccount("username = ?", username)
		if err != nil {
			t.Fatal(err)
		}
		return account
	}
	a, other := createAccount("subscriberA"), createAccount("subscriberOther")
	const panelHost = "a.example.com"
	issueToken := func(id int64) string {
		t.Helper()
		link, err := Hysteria2SubscribeUrl(id, "https:", panelHost)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(link, "https://"+panelHost+"/hui/sub/")
	}
	token, otherToken := issueToken(*a.Id), issueToken(*other.Id)
	const originalURL = "https://b.example.com/base/hui/sub/test-only-upstream-token"
	const rotatedPassword = "remote-second+#"
	upstreamNode := bo.Hysteria2{
		Name: "B node", Type: "hysteria2", Server: "b-node.example.com", Port: "8443", Ports: "8443,10000-10100",
		Password: "remote-first+#", Sni: "tls.example.com", Obfs: "salamander", ObfsPassword: "obfs+#", SkipCertVerify: true,
	}
	var mode atomic.Int32
	var requests atomic.Int32
	badRequest := atomic.Bool{}
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get(SubscriptionLocalOnlyHeader) != "1" || !strings.Contains(r.UserAgent(), "Clash") {
			badRequest.Store(true)
		}
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			_, _ = io.WriteString(w, `{"code":50000,"type":"no","message":"wrong password","data":null}`)
		case 3:
			http.Redirect(w, r, "https://b.example.com/hui/sub/redirected", http.StatusFound)
		case 4:
			_, _ = io.WriteString(w, strings.Repeat(" ", maxSubscriptionSize+1))
		default:
			node := upstreamNode
			if mode.Load() == 5 {
				node.Password = rotatedPassword
			}
			body, err := renderSubscriptionYAML([]bo.Hysteria2{node, node}, constant.Clash)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, body+"rules:\n  - MATCH,PROXY\n")
		}
	}))
	t.Cleanup(remote.Close)
	productionClient := subscriptionHTTPClient
	transport := remote.Client().Transport.(*http.Transport).Clone()
	subscriptionHTTPClient = &http.Client{Transport: transport, CheckRedirect: productionClient.CheckRedirect}
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, remote.Listener.Addr().String())
	}
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		subscriptionHTTPClient = productionClient
	})
	ctx := context.Background()
	for _, link := range []string{"https://a.example.com/hui/sub/self", "https://127.0.0.1/hui/sub/local", "https://b.example.com/login"} {
		if _, err := SaveSubscriptionSource(ctx, *a.Id, 0, "", link, panelHost); err == nil {
			t.Fatalf("accepted invalid source %q", link)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("invalid sources caused an outbound request")
	}
	source, err := SaveSubscriptionSource(ctx, *a.Id, 0, "备用", originalURL, panelHost)
	if err != nil || source.Status != sourceReady || source.Host != "b.example.com" || source.NodeCount != 1 {
		t.Fatalf("source was not saved: %+v %v", source, err)
	}
	if len(source.Nodes) != 1 || source.Nodes[0].Name != upstreamNode.Name || source.Nodes[0].Server != upstreamNode.Server {
		t.Fatal("the source should list the original node name and address")
	}
	if _, err := SaveSubscriptionSource(ctx, *a.Id, 0, "", "https://B.example.com:443/base/hui/sub/test-only-upstream-token", panelHost); err == nil {
		t.Fatal("accepted duplicate source")
	}
	if requests.Load() != 1 || badRequest.Load() {
		t.Fatal("initial refresh did not request only B's local nodes")
	}
	if issueToken(*a.Id) != token {
		t.Fatal("saving a source changed A's subscription link")
	}
	assertNodes := func(token string, localOnly bool, password string) {
		t.Helper()
		info, body, err := Hysteria2Subscribe(token, constant.Clash, panelHost, localOnly)
		if err != nil || !strings.Contains(info, "upload=0; download=0") {
			t.Fatalf("could not render A's subscription: %v", err)
		}
		var config bo.ClashConfig
		if err := yaml.Unmarshal([]byte(body), &config); err != nil {
			t.Fatal(err)
		}
		want := 1
		if password != "" {
			want = 2
		}
		if len(config.Proxies) != want || config.Proxies[0].Server != panelHost || len(config.ProxyGroups) != 1 || len(config.ProxyGroups[0].Proxies) != want {
			t.Fatal("wrong node list or proxy group")
		}
		if want == 2 {
			node := config.Proxies[1]
			if node.Password != password || node.Name != upstreamNode.Name || node.Ports != upstreamNode.Ports || node.Sni != upstreamNode.Sni || node.ObfsPassword != upstreamNode.ObfsPassword || !node.SkipCertVerify {
				t.Fatal("remote Hysteria 2 parameters were not preserved")
			}
		}
		if strings.Contains(body, "备用") || strings.Contains(body, "test-only-upstream-token") || strings.Contains(body, "rules:") {
			t.Fatal("unrelated upstream configuration was published")
		}
	}
	assertNodes(token, false, upstreamNode.Password)
	assertNodes(token, true, "")
	assertNodes(otherToken, false, "")
	_, body, err := Hysteria2Subscribe(token, constant.Shadowrocket, panelHost, false)
	var shadowrocket bo.ClashConfig
	if err != nil || yaml.Unmarshal([]byte(body), &shadowrocket) != nil || len(shadowrocket.Proxies) != 2 || shadowrocket.Proxies[1].Name != upstreamNode.Name || shadowrocket.Proxies[1].Obfs != upstreamNode.ObfsPassword {
		t.Fatal("Shadowrocket configuration did not contain the remote node")
	}
	_, body, err = Hysteria2Subscribe(token, constant.V2rayN, panelHost, false)
	links := strings.Split(body, "\n")
	if err != nil || len(links) != 2 {
		t.Fatal("v2rayN subscription did not contain two URIs")
	}
	nodeURL, err := url.Parse(links[1])
	if err != nil || nodeURL.Fragment != upstreamNode.Name || nodeURL.User.Username() != upstreamNode.Password || !strings.Contains(links[1], "remote-first%2B") ||
		nodeURL.Query().Get("mport") != upstreamNode.Ports || nodeURL.Query().Get("obfs-password") != upstreamNode.ObfsPassword {
		t.Fatal("v2rayN remote URI did not preserve the node parameters")
	}
	if requests.Load() != 1 {
		t.Fatal("subscription request contacted B instead of using the cache")
	}
	if _, err := RefreshSubscriptionSource(ctx, *other.Id, source.ID); !errors.Is(err, dao.ErrSubscriptionSourceNotFound) {
		t.Fatalf("another account could refresh A's source: %v", err)
	}
	for _, failure := range []int32{1, 3, 4} {
		mode.Store(failure)
		before := requests.Load()
		view, err := RefreshSubscriptionSource(ctx, *a.Id, source.ID)
		if err != nil || view.Status != sourceStale || view.LastSuccessAt != source.LastSuccessAt || requests.Load() != before+1 {
			t.Fatalf("source did not preserve cache or followed a redirect: %v", err)
		}
		assertNodes(token, false, upstreamNode.Password)
	}
	if _, err := SaveSubscriptionSource(ctx, *a.Id, source.ID, "replacement", "https://b.example.com/hui/legacy.userpass", panelHost); err == nil {
		t.Fatal("replaced a source that could not be fetched")
	}
	assertNodes(token, false, upstreamNode.Password)
	stored, err := dao.GetSubscriptionSource(*a.Id, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.LastSuccessAt = time.Now().Add(-25 * time.Hour).UnixMilli()
	stored.LastAttemptAt = time.Now().Add(-16 * time.Minute).UnixMilli()
	if err := dao.UpdateSubscriptionSource(stored); err != nil {
		t.Fatal(err)
	}
	assertNodes(token, false, "")
	mode.Store(5)
	RefreshDueSubscriptionSources()
	assertNodes(token, false, rotatedPassword)
	mode.Store(2)
	view, err := RefreshSubscriptionSource(ctx, *a.Id, source.ID)
	if err != nil || view.Status != sourceDenied || view.NodeCount != 0 {
		t.Fatalf("B's denial did not invalidate the cache: %v", err)
	}
	assertNodes(token, false, "")
	mode.Store(0)
	legacy, err := SaveSubscriptionSource(ctx, *a.Id, source.ID, "备用", "https://b.example.com/hui/legacy.user%2Bpass", panelHost)
	if err != nil || legacy.ID != source.ID {
		t.Fatalf("legacy URL replacement failed: %v", err)
	}
	assertNodes(token, false, upstreamNode.Password)
	if err := DeleteSubscriptionSource(*a.Id, source.ID); err != nil {
		t.Fatal(err)
	}
	if err := dao.UpdateSubscriptionSource(stored); !errors.Is(err, dao.ErrSubscriptionSourceConflict) {
		t.Fatalf("a stale refresh wrote back a deleted source: %v", err)
	}
	assertNodes(token, false, "")
	if _, err := SaveSubscriptionSource(ctx, *a.Id, 0, "", originalURL, panelHost); err != nil {
		t.Fatal(err)
	}
	if err := DeleteAccount([]int64{*a.Id}); err != nil {
		t.Fatal(err)
	}
	if remaining, err := dao.ListSubscriptionSources(*a.Id); err != nil || len(remaining) != 0 {
		t.Fatal("deleting the account left subscription sources behind")
	}
}

func TestSubscriptionYAMLPreservesUniqueOriginalNames(t *testing.T) {
	nodes := []bo.Hysteria2{{Name: "同名"}, {Name: "同名"}, {Name: "同名 (2)"}, {Name: "PROXY"}}
	body, err := renderSubscriptionYAML(nodes, constant.Shadowrocket)
	if err != nil {
		t.Fatal(err)
	}
	var config bo.ClashConfig
	if err := yaml.Unmarshal([]byte(body), &config); err != nil {
		t.Fatal(err)
	}
	want := []string{"同名", "同名 (3)", "同名 (2)", "PROXY (2)"}
	got := make([]string, 0, len(config.Proxies))
	for _, node := range config.Proxies {
		got = append(got, node.Name)
	}
	if !slices.Equal(got, want) || !slices.Equal(config.ProxyGroups[0].Proxies, want) || nodes[1].Name != "同名" {
		t.Fatalf("unexpected proxy names or references: %v", got)
	}
}

func TestSubscriptionSourcePublicAddresses(t *testing.T) {
	for _, address := range []string{
		"127.0.0.1", "[::1]", "[::ffff:127.0.0.1]", "10.0.0.1", "169.254.169.254", "100.64.0.1", "[fc00::1]", "[fe80::1]",
	} {
		if _, _, err := parseSubscriptionSourceURL("https://" + address + "/hui/sub/token"); !errors.Is(err, errUnsafeSourceAddress) {
			t.Fatalf("expected unsafe address error for %s, got %v", address, err)
		}
	}
	if conn, err := dialPublicSubscription(context.Background(), "tcp", "localhost:443"); conn != nil || !errors.Is(err, errUnsafeSourceAddress) {
		t.Fatalf("DNS-resolved loopback was not blocked: %v", err)
	}
	link, _, err := parseSubscriptionSourceURL("https://B.Example.COM.:0443/base/hui/user.pass%2bword")
	if err != nil || link.String() != "https://b.example.com/base/hui/user.pass%2Bword" {
		t.Fatalf("legacy link was not normalized correctly: %v", err)
	}
	view := subscriptionSourceView(entity.SubscriptionSource{URL: link.String()}, time.Now())
	encoded, _ := json.Marshal(view)
	if strings.Contains(string(encoded), "pass") || view.Host != "b.example.com" {
		t.Fatal("source metadata disclosed the legacy connection password")
	}
}
