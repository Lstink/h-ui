package service

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
	"h-ui/dao"
	"h-ui/model/bo"
	"h-ui/model/constant"
	"h-ui/util"
)

func localSubscriptionNode(config bo.Hysteria2ServerConfig, password, host string) (bo.Hysteria2, error) {
	if config.Listen == nil || *config.Listen == "" {
		return bo.Hysteria2{}, errors.New("hysteria2 config is empty")
	}
	_, port, err := net.SplitHostPort(*config.Listen)
	if err != nil || !validNodePort(port) {
		return bo.Hysteria2{}, errors.New("invalid hysteria2 listen address")
	}
	client, err := getHysteria2ClientExport(host, config)
	if err != nil {
		return bo.Hysteria2{}, err
	}
	name, err := configValueOrEmpty(constant.Hysteria2ConfigRemark)
	if err != nil {
		return bo.Hysteria2{}, err
	}
	if name == "" {
		name = "hysteria2"
	}
	ports, err := configValueOrEmpty(constant.Hysteria2ConfigPortHopping)
	if err != nil {
		return bo.Hysteria2{}, err
	}
	node := bo.Hysteria2{
		Name: name, Type: "hysteria2", Server: client.serverHost, Port: port, Ports: ports, Password: password,
		Sni: client.sni, SkipCertVerify: client.insecure,
	}
	if config.Bandwidth != nil {
		if config.Bandwidth.Up != nil {
			node.Up = *config.Bandwidth.Up
		}
		if config.Bandwidth.Down != nil {
			node.Down = *config.Bandwidth.Down
		}
	}
	if config.Obfs != nil && config.Obfs.Type != nil && *config.Obfs.Type == "salamander" &&
		config.Obfs.Salamander != nil && config.Obfs.Salamander.Password != nil && *config.Obfs.Salamander.Password != "" {
		node.Obfs, node.ObfsPassword = "salamander", *config.Obfs.Salamander.Password
	}
	return node, nil
}

func subscriptionNodeKey(node bo.Hysteria2) bo.Hysteria2 {
	node.Name, node.Up, node.Down = "", "", ""
	node.Server = strings.TrimSuffix(strings.ToLower(node.Server), ".")
	node.Sni = strings.TrimSuffix(strings.ToLower(node.Sni), ".")
	return node
}

func subscriptionNodeName(node bo.Hysteria2) string {
	if strings.TrimSpace(node.Name) == "" {
		return node.Server
	}
	return node.Name
}

func mergedSubscriptionNodes(local bo.Hysteria2, accountID int64, localOnly bool) []bo.Hysteria2 {
	nodes := []bo.Hysteria2{local}
	if localOnly {
		return nodes
	}
	sources, err := dao.ListSubscriptionSources(accountID)
	if err != nil {
		logrus.Warn("could not load cached subscription nodes")
		return nodes
	}
	seen := map[bo.Hysteria2]bool{subscriptionNodeKey(local): true}
	now := time.Now()
	for _, source := range sources {
		for _, node := range usableSubscriptionNodes(source, now) {
			key := subscriptionNodeKey(node)
			if seen[key] {
				continue
			}
			seen[key] = true
			node.Name = subscriptionNodeName(node)
			nodes = append(nodes, node)
		}
	}
	return nodes
}

func renderSubscriptionYAML(nodes []bo.Hysteria2, clientType string) (string, error) {
	const groupName = "PROXY"
	// Clash-compatible configurations index nodes and policy groups by name.
	used := map[string]bool{
		groupName: true, "DIRECT": true, "REJECT": true, "REJECT-DROP": true,
		"COMPATIBLE": true, "PASS": true, "PASS-RULE": true, "GLOBAL": true,
	}
	originalNames := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		originalNames[node.Name] = true
	}
	names := make([]string, 0, len(nodes))
	proxies := make([]bo.Hysteria2, 0, len(nodes))
	for _, node := range nodes {
		if used[node.Name] {
			for suffix := 2; ; suffix++ {
				candidate := fmt.Sprintf("%s (%d)", node.Name, suffix)
				if !used[candidate] && !originalNames[candidate] {
					node.Name = candidate
					break
				}
			}
		}
		used[node.Name] = true
		names = append(names, node.Name)
		if clientType == constant.Shadowrocket && node.Obfs == "salamander" {
			node.Obfs, node.ObfsPassword = node.ObfsPassword, ""
		}
		proxies = append(proxies, node)
	}
	config := bo.ClashConfig{
		Proxies:     proxies,
		ProxyGroups: []bo.ProxyGroup{{Name: groupName, Type: "select", Proxies: names}},
	}
	body, err := yaml.Marshal(config)
	if err != nil {
		return "", err
	}
	if clientType == constant.Clash {
		extension, err := GetConfig(constant.ClashExtension)
		if err != nil {
			return "", err
		}
		if extension.Value != nil {
			return string(body) + *extension.Value, nil
		}
	}
	return string(body), nil
}

func localSubscriptionECH(config bo.Hysteria2ServerConfig) string {
	if config.Ech == nil || config.Ech.KeyPath == "" {
		return ""
	}
	ech, err := util.ReadEchConfigList(config.Ech.KeyPath)
	if err != nil {
		logrus.Warnf("read ECH config list err: %v", err)
		return ""
	}
	return ech
}

func subscriptionNodeURI(node bo.Hysteria2, ech string) string {
	query := url.Values{"insecure": {"0"}}
	if node.SkipCertVerify {
		query.Set("insecure", "1")
	}
	if node.Sni != "" {
		query.Set("sni", node.Sni)
		query.Set("peer", node.Sni)
	}
	if node.Obfs != "" {
		query.Set("obfs", node.Obfs)
		query.Set("obfs-password", node.ObfsPassword)
	}
	if node.Ports != "" {
		query.Set("mport", node.Ports)
	}
	if node.Down != "" {
		query.Set("downmbps", node.Down)
	}
	if ech != "" {
		query.Set("ech", ech)
	}
	// Keep literal plus signs intact in clients that use query decoding for URI auth.
	auth := strings.ReplaceAll(url.User(node.Password).String(), "+", "%2B")
	suffix := url.URL{Path: "/", RawQuery: query.Encode(), Fragment: node.Name}
	return "hysteria2://" + auth + "@" + net.JoinHostPort(node.Server, node.Port) + suffix.String()
}
