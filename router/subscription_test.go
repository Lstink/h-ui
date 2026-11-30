package router

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"
	"h-ui/dao"
	"h-ui/model/bo"
	"h-ui/model/constant"
	"h-ui/model/entity"
	"h-ui/service"
)

func TestAccountSubscriptionCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HUI_DATA", dir+string(os.PathSeparator))
	if err := os.Mkdir(filepath.Join(dir, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := dao.InitSql(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dao.CloseSqliteDB() })

	legacyUser := "legacyuser"
	legacyPassword := "legacyuser.old+%#pass"
	oldBackup := []entity.Account{{Username: &legacyUser, ConPass: &legacyPassword}}
	if err := service.UpsertAccount(oldBackup); err != nil {
		t.Fatal(err)
	}
	if err := dao.CloseSqliteDB(); err != nil {
		t.Fatal(err)
	}
	legacyDB, err := sql.Open("sqlite", filepath.Join(dir, constant.SqliteDBPath))
	if err != nil {
		t.Fatal(err)
	}
	defer legacyDB.Close()
	for _, query := range []string{
		"DROP TABLE subscription_source",
		"DROP INDEX account_subscription_token_index",
		"ALTER TABLE account DROP COLUMN subscription_token",
	} {
		if _, err := legacyDB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.InitSql(""); err != nil {
		t.Fatal(err)
	}
	listen := ":443"
	if err := service.SetHysteria2Config(bo.Hysteria2ServerConfig{Listen: &listen}); err != nil {
		t.Fatal(err)
	}
	webContext := "/panel"
	if err := service.UpdateConfig(constant.HUIWebContext, webContext); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	Router(engine, &webContext)

	request := func(method, target, body, bearer, userAgent string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", userAgent)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		engine.ServeHTTP(res, req)
		return res
	}
	checkResult := func(res *httptest.ResponseRecorder, wantSuccess bool) json.RawMessage {
		t.Helper()
		var result struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if (result.Code == constant.CodeSuccess) != wantSuccess {
			t.Fatalf("unexpected API result %d: %s", result.Code, result.Message)
		}
		return result.Data
	}
	const base = "/panel/hui"
	var session struct{ AccessToken string }
	if err := json.Unmarshal(checkResult(request(http.MethodPost, base+"/auth/login",
		`{"username":"sysadmin","pass":"sysadmin"}`, "", "browser"), true), &session); err != nil {
		t.Fatal(err)
	}

	const username = "proxyuser"
	checkResult(request(http.MethodPost, base+"/account/saveAccount",
		`{"username":"proxyuser","conPass":"","quota":-1,"expireTime":253370736000000,"deviceNo":3,"deleted":0}`,
		session.AccessToken, "browser"), true)
	account, err := dao.GetAccount("username = ?", username)
	if err != nil {
		t.Fatal(err)
	}
	if *account.Pass != "" || len(*account.ConPass) != 32 || strings.Contains(*account.ConPass, username) {
		t.Fatal("new account should have an empty login password and a random connection password")
	}
	connectionPassword := *account.ConPass

	issueLink := func(id int64) string {
		t.Helper()
		var data struct{ URL string }
		target := fmt.Sprintf("%s/hysteria2/hysteria2SubscribeUrl?accountId=%d&protocol=https%%3A&host=panel.example", base, id)
		if err := json.Unmarshal(checkResult(request(http.MethodGet, target, "", session.AccessToken, "browser"), true), &data); err != nil {
			t.Fatal(err)
		}
		return data.URL
	}
	const linkPrefix = "https://panel.example/panel/hui/sub/"
	link := issueLink(*account.Id)
	if !strings.HasPrefix(link, linkPrefix) || len(strings.TrimPrefix(link, linkPrefix)) != 32 || strings.Contains(link, connectionPassword) {
		t.Fatal("subscription URL should contain only its independent token")
	}
	if issueLink(*account.Id) != link {
		t.Fatal("reissuing the link changed its token")
	}
	token := strings.TrimPrefix(link, linkPrefix)
	subscription := request(http.MethodGet, link, "", "", "Clash")
	var config struct {
		Proxies []bo.Hysteria2 `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(subscription.Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Proxies) != 1 || config.Proxies[0].Password != connectionPassword || subscription.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("subscription should provide only the node credential for connection and prevent caching")
	}
	if !strings.Contains(subscription.Header().Get("subscription-userinfo"), "expire=253370736000") {
		t.Fatal("a dated account should publish its expiration in seconds")
	}
	for _, credential := range []string{connectionPassword, token} {
		body, err := json.Marshal(map[string]string{"username": username, "pass": credential})
		if err != nil {
			t.Fatal(err)
		}
		checkResult(request(http.MethodPost, base+"/auth/login", string(body), "", "browser"), false)
	}
	checkResult(request(http.MethodGet, base+"/account/getAccountInfo", "", token, "browser"), false)
	checkResult(request(http.MethodGet, base+"/"+connectionPassword, "", "", "Clash"), false)
	checkResult(request(http.MethodGet, base+"/sub/"+connectionPassword, "", "", "Clash"), false)
	checkResult(request(http.MethodPost, base+"/account/saveAccount",
		`{"username":"proxynew","conPass":"legacy.alias","quota":-1,"expireTime":253370736000000,"deviceNo":3,"deleted":0}`,
		session.AccessToken, "browser"), false)
	checkResult(request(http.MethodPost, base+"/account/saveAccount",
		fmt.Sprintf(`{"username":"proxynew","conPass":%q,"quota":-1,"expireTime":253370736000000,"deviceNo":3,"deleted":0}`, connectionPassword),
		session.AccessToken, "browser"), false)

	const legacyLink = "https://panel.example" + base + "/"
	legacyAccount, err := dao.GetAccount("username = ?", legacyUser)
	if err != nil {
		t.Fatal(err)
	}
	legacyOpaqueLink := issueLink(*legacyAccount.Id)
	legacy := request(http.MethodGet, legacyLink+url.QueryEscape(legacyPassword), "", "", "v2rayN")
	nodeURI, err := base64.StdEncoding.DecodeString(legacy.Body.String())
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(string(nodeURI))
	if err != nil || parsed.User.Username() != legacyPassword {
		t.Fatal("legacy subscription did not preserve the connection credential")
	}
	if err = service.UpsertAccount(oldBackup); err != nil {
		t.Fatal(err)
	}
	if issueLink(*legacyAccount.Id) != legacyOpaqueLink {
		t.Fatal("importing an older backup changed the subscription link")
	}

	sourcesPath := fmt.Sprintf("%s/account/%d/subscriptionSources", base, *account.Id)
	checkResult(request(http.MethodGet, sourcesPath, "", token, "browser"), false)
	checkResult(request(http.MethodPost, sourcesPath, `{"url":"https://panel.example/panel/hui/sub/self"}`, session.AccessToken, "browser"), false)
	snapshot, err := json.Marshal([]bo.Hysteria2{{
		Name: "Remote", Type: "hysteria2", Server: "remote.example", Port: "443", Password: "remote-connect-only",
	}})
	if err != nil {
		t.Fatal(err)
	}
	source := entity.SubscriptionSource{
		AccountID: *account.Id, Name: "B", URL: "https://remote.example/hui/sub/private-path", Snapshot: string(snapshot),
		Status: "ready", LastSuccessAt: time.Now().UnixMilli(), Revision: 1,
	}
	if err := dao.CreateSubscriptionSource(&source, 10); err != nil {
		t.Fatal(err)
	}
	metadata := checkResult(request(http.MethodGet, sourcesPath, "", session.AccessToken, "browser"), true)
	if !bytes.Contains(metadata, []byte("remote.example")) || bytes.Contains(metadata, []byte("private-path")) || bytes.Contains(metadata, []byte("remote-connect-only")) {
		t.Fatal("source list exposed credentials or omitted the hostname")
	}
	nodesPath := fmt.Sprintf("%s/account/%d/subscriptionNodes", base, *account.Id)
	checkResult(request(http.MethodGet, nodesPath, "", token, "browser"), false)
	nodesMetadata := checkResult(request(http.MethodGet, nodesPath, "", session.AccessToken, "browser"), true)
	var overview service.SubscriptionNodeManagementView
	if err := json.Unmarshal(nodesMetadata, &overview); err != nil {
		t.Fatal(err)
	}
	if overview.LocalNode == nil || overview.LocalNode.Name != "hysteria2" || len(overview.Sources) != 1 ||
		overview.Sources[0].Name != "B" || len(overview.Sources[0].Nodes) != 1 || overview.Sources[0].Nodes[0].Name != "Remote" {
		t.Fatal("node management should separate the local node from the remote source and preserve the remote node name")
	}
	for _, credential := range []string{"private-path", "remote-connect-only", connectionPassword} {
		if bytes.Contains(nodesMetadata, []byte(credential)) {
			t.Fatal("node management disclosed a subscription or connection credential")
		}
	}
	otherNodesPath := fmt.Sprintf("%s/account/%d/subscriptionNodes", base, *legacyAccount.Id)
	var otherOverview service.SubscriptionNodeManagementView
	if err := json.Unmarshal(checkResult(request(http.MethodGet, otherNodesPath, "", session.AccessToken, "browser"), true), &otherOverview); err != nil || len(otherOverview.Sources) != 0 {
		t.Fatal("node management included a different account's subscription sources")
	}
	checkResult(request(http.MethodDelete, fmt.Sprintf("%s/account/%d/subscriptionSources/%d", base, *legacyAccount.Id, source.ID), "", session.AccessToken, "browser"), false)
	merged := request(http.MethodGet, link, "", "", "v2rayN")
	mergedURIs, err := base64.StdEncoding.DecodeString(merged.Body.String())
	if err != nil || len(strings.Split(string(mergedURIs), "\n")) != 2 || !bytes.Contains(mergedURIs, []byte("remote-connect-only")) {
		t.Fatal("the original subscription did not return two encoded URIs")
	}
	localOnly := httptest.NewRequest(http.MethodGet, link, nil)
	localOnly.Header.Set(service.SubscriptionLocalOnlyHeader, "1")
	localResponse := httptest.NewRecorder()
	engine.ServeHTTP(localResponse, localOnly)
	if !bytes.Contains(localResponse.Body.Bytes(), []byte(connectionPassword)) || bytes.Contains(localResponse.Body.Bytes(), []byte("remote-connect-only")) {
		t.Fatal("the local-only subscription response contained the wrong nodes")
	}
	checkResult(request(http.MethodDelete, fmt.Sprintf("%s/%d", sourcesPath, source.ID), "", session.AccessToken, "browser"), true)

	checkResult(request(http.MethodPost, base+"/account/saveAccount",
		`{"username":"foreverUser","quota":-1,"expireTime":-1,"deviceNo":3,"deleted":0}`,
		session.AccessToken, "browser"), true)
	forever, err := dao.GetAccount("username = ?", "foreverUser")
	if err != nil || *forever.ExpireTime != constant.NoAccountExpiration {
		t.Fatalf("could not save a non-expiring account: %v", err)
	}
	foreverLink, err := service.Hysteria2SubscribeUrl(*forever.Id, "https:", "panel.example")
	if err != nil {
		t.Fatal(err)
	}
	foreverSubscription := request(http.MethodGet, foreverLink, "", "", "Clash")
	userinfo := foreverSubscription.Header().Get("subscription-userinfo")
	if !strings.Contains(userinfo, "total=-1") || strings.Contains(userinfo, "expire=") {
		t.Fatal("a non-expiring subscription should publish its quota without an expiration")
	}
	now := time.Now().UnixMilli()
	if _, err := dao.GetAccountForConnection(*forever.ConPass, now); err != nil {
		t.Fatalf("a non-expiring account should be able to connect: %v", err)
	}
	kicked, err := dao.ListAccountsToKick([]string{*forever.Username, legacyUser}, now)
	if err != nil || len(kicked) != 1 || *kicked[0].Username != legacyUser {
		t.Fatalf("the kick job should retain the non-expiring account and kick the expired account: %v", err)
	}
	checkResult(request(http.MethodPost, base+"/account/updateAccount",
		fmt.Sprintf(`{"id":%d,"expireTime":%d}`, *forever.Id, now), session.AccessToken, "browser"), true)
	if _, err := dao.GetAccountForConnection(*forever.ConPass, now); err == nil {
		t.Fatal("an account set to expire at the current time should be blocked")
	}

	if err = dao.UpdateAccount([]int64{1}, map[string]interface{}{"con_pass": "sysadmin.sysadmin"}); err != nil {
		t.Fatal(err)
	}
	checkResult(request(http.MethodGet, legacyLink+"sysadmin.sysadmin", "", "", "Clash"), false)
	checkResult(request(http.MethodGet, base+"/hysteria2/hysteria2SubscribeUrl?accountId=1&protocol=https%3A&host=panel.example",
		"", session.AccessToken, "browser"), false)

	checkResult(request(http.MethodPost, base+"/account/updateAccount",
		fmt.Sprintf(`{"id":%d,"deleted":1}`, *account.Id), session.AccessToken, "browser"), true)
	checkResult(request(http.MethodGet, link, "", "", "Clash"), false)
}
