package service

import (
	"errors"
	"fmt"
	"h-ui/dao"
	"h-ui/model/bo"
	"h-ui/model/constant"
	"h-ui/model/entity"
	"h-ui/proxy"
	"h-ui/util"
	"net"
	"strings"
	"time"
)

type hysteria2ClientExport struct {
	serverHost string
	sni        string
	insecure   bool
}

func configValueOrEmpty(key string) (string, error) {
	config, err := dao.GetConfig("key = ?", key)
	if err != nil {
		return "", err
	}
	if config.Value == nil {
		return "", nil
	}
	return strings.TrimSpace(*config.Value), nil
}

func parseInsecureConfig(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func subscriptionHostname(address string) string {
	if hostname, _, err := net.SplitHostPort(address); err == nil {
		return hostname
	}
	return strings.Trim(address, "[]")
}

func getHysteria2ClientExport(fallbackHost string, hysteria2Config bo.Hysteria2ServerConfig) (hysteria2ClientExport, error) {
	export := hysteria2ClientExport{
		serverHost: subscriptionHostname(fallbackHost),
	}

	nodeHost, err := configValueOrEmpty(constant.Hysteria2ConfigNodeHost)
	if err != nil {
		return export, err
	}
	if nodeHost != "" {
		export.serverHost = subscriptionHostname(nodeHost)
	}

	sni, err := configValueOrEmpty(constant.Hysteria2ConfigSni)
	if err != nil {
		return export, err
	}
	if sni != "" {
		export.sni = sni
	} else if hysteria2Config.ACME != nil &&
		hysteria2Config.ACME.Domains != nil &&
		len(hysteria2Config.ACME.Domains) > 0 {
		export.sni = hysteria2Config.ACME.Domains[0]
	}

	insecureValue, err := configValueOrEmpty(constant.Hysteria2ConfigInsecure)
	if err != nil {
		return export, err
	}
	export.insecure = parseInsecureConfig(insecureValue)

	return export, nil
}

func Hysteria2Auth(conPass string) (int64, string, error) {
	if !Hysteria2IsRunning() {
		return 0, "", errors.New("hysteria2 is not running")
	}

	now := time.Now().UnixMilli()
	account, err := dao.GetAccount("con_pass = ? and deleted = 0 and (quota < 0 or quota > download + upload) and ? < expire_time and ? > kick_util_time", conPass, now, now)
	if err != nil {
		return 0, "", err
	}

	// 限制设备数
	onlineUsers, err := Hysteria2Online()
	if err != nil {
		return 0, "", err
	}
	device, exist := onlineUsers[*account.Username]
	if exist && *account.DeviceNo <= device {
		return 0, "", errors.New("device limited")
	}

	return *account.Id, *account.Username, nil
}

func Hysteria2Online() (map[string]int64, error) {
	if !Hysteria2IsRunning() {
		return map[string]int64{}, nil
	}
	apiPort, err := GetHysteria2ApiPort()
	if err != nil {
		return nil, errors.New("get hysteria2 apiPort err")
	}
	jwtSecretConfig, err := dao.GetConfig("key = ?", constant.JwtSecret)
	if err != nil {
		return nil, err
	}
	onlineUsers, err := proxy.NewHysteria2Api(apiPort).OnlineUsers(*jwtSecretConfig.Value)
	if err != nil {
		return nil, err
	}
	return onlineUsers, nil
}

func Hysteria2Kick(ids []int64, kickUtilTime int64) error {
	if !Hysteria2IsRunning() {
		return errors.New("hysteria2 is not running")
	}
	if err := dao.UpdateAccount(ids, map[string]interface{}{"kick_util_time": kickUtilTime}); err != nil {
		return err
	}

	accounts, err := dao.ListAccount("id in ?", ids)
	if err != nil {
		return err
	}
	var keys []string
	for _, item := range accounts {
		keys = append(keys, *item.Username)
	}
	apiPort, err := GetHysteria2ApiPort()
	if err != nil {
		return errors.New("get hysteria2 apiPort err")
	}
	jwtSecretConfig, err := dao.GetConfig("key = ?", constant.JwtSecret)
	if err != nil {
		return err
	}
	if err = proxy.NewHysteria2Api(apiPort).KickUsers(keys, *jwtSecretConfig.Value); err != nil {
		return err
	}
	return nil
}

func Hysteria2SubscribeUrl(accountId int64, protocol string, host string) (string, error) {
	account, err := dao.GetAccount("id = ?", accountId)
	if err != nil {
		return "", err
	}
	if _, err := shareableConnectionPassword(account); err != nil {
		return "", err
	}
	config, err := dao.GetConfig("key = ?", constant.HUIWebContext)
	if err != nil {
		return "", err
	}
	webContext := ""
	if config.Value != nil && *config.Value != "/" && strings.HasPrefix(*config.Value, "/") {
		webContext = strings.TrimRight(*config.Value, "/")
	}
	if account.SubscriptionToken == nil {
		token, err := util.RandomToken()
		if err != nil {
			return "", err
		}
		if err = dao.SetAccountSubscriptionTokenIfMissing(accountId, token); err != nil {
			return "", errors.New(constant.SysError)
		}
		account, err = dao.GetAccount("id = ?", accountId)
		if err != nil {
			return "", err
		}
		if account.SubscriptionToken == nil {
			return "", errors.New(constant.SysError)
		}
	}
	return fmt.Sprintf("%s//%s%s/hui/sub/%s", protocol, host, webContext, *account.SubscriptionToken), nil
}

func Hysteria2Subscribe(token, clientType, host string, localOnly bool) (string, string, error) {
	return hysteria2Subscribe("subscription_token = ? and deleted = 0", token, clientType, host, localOnly)
}

func Hysteria2LegacySubscribe(password, clientType, host string, localOnly bool) (string, string, error) {
	if !strings.Contains(password, ".") {
		return "", "", errors.New(constant.WrongPassword)
	}
	return hysteria2Subscribe("con_pass = ? and deleted = 0", password, clientType, host, localOnly)
}

func shareableConnectionPassword(account entity.Account) (string, error) {
	if account.ConPass == nil || *account.ConPass == "" {
		return "", errors.New("connection password is empty")
	}
	password := *account.ConPass
	if *account.Role == "admin" && account.Pass != nil && *account.Pass != "" {
		if containsLoginPassword(password, *account.Pass) {
			return "", errors.New("set a connection password different from the administrator login password before sharing")
		}
	}
	return password, nil
}

func containsLoginPassword(connectionPassword string, loginHash string) bool {
	for {
		if util.SHA224String(connectionPassword) == loginHash {
			return true
		}
		_, suffix, legacy := strings.Cut(connectionPassword, ".")
		if !legacy {
			return false
		}
		connectionPassword = suffix
	}
}

func hysteria2Subscribe(accountFilter, credential, clientType, host string, localOnly bool) (string, string, error) {
	account, err := dao.GetAccount(accountFilter, credential)
	if err != nil {
		return "", "", err
	}
	password, err := shareableConnectionPassword(account)
	if err != nil {
		return "", "", err
	}
	config, err := GetHysteria2Config()
	if err != nil {
		return "", "", err
	}
	localNode, err := localSubscriptionNode(config, password, host)
	if err != nil {
		return "", "", err
	}
	switch clientType {
	case constant.Clash, constant.Shadowrocket:
		nodes := mergedSubscriptionNodes(localNode, *account.Id, localOnly)
		body, err := renderSubscriptionYAML(nodes, clientType)
		if err != nil {
			return "", "", err
		}
		userInfo := fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d",
			*account.Upload, *account.Download, *account.Quota, *account.ExpireTime/1000)
		return userInfo, body, nil
	case constant.V2rayN:
		nodes := mergedSubscriptionNodes(localNode, *account.Id, localOnly)
		uris := []string{subscriptionNodeURI(localNode, localSubscriptionECH(config))}
		for _, node := range nodes[1:] {
			uris = append(uris, subscriptionNodeURI(node, ""))
		}
		return "", strings.Join(uris, "\n"), nil
	default:
		return "", "", nil
	}
}

func Hysteria2Url(accountId int64, hostname string) (string, error) {
	account, err := dao.GetAccount("id = ?", accountId)
	if err != nil {
		return "", err
	}
	password, err := shareableConnectionPassword(account)
	if err != nil {
		return "", err
	}
	config, err := GetHysteria2Config()
	if err != nil {
		return "", err
	}
	node, err := localSubscriptionNode(config, password, hostname)
	if err != nil {
		return "", err
	}
	return subscriptionNodeURI(node, localSubscriptionECH(config)), nil
}
