package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
	"h-ui/model/bo"
	"h-ui/model/constant"
)

const SubscriptionLocalOnlyHeader = "X-HUI-Local-Only"

const (
	maxSubscriptionSize = 512 << 10
	maxNodesPerSource   = 20
	subscriptionTimeout = 5 * time.Second
)

var (
	errInvalidSourceURL    = errors.New("enter a public HTTPS h-ui subscription link")
	errUnsafeSourceAddress = errors.New("subscription server must resolve to public addresses")
	errSourceDenied        = errors.New("remote subscription is no longer available")
	errSourceFetch         = errors.New("could not download the remote subscription")
	errInvalidSourceNodes  = errors.New("remote subscription must contain supported Hysteria 2 nodes")
	errSelfSubscription    = errors.New("cannot add this panel's subscription as a source")
	subscriptionFetchSlots = make(chan struct{}, 4)
)

var subscriptionHTTPClient = &http.Client{
	Timeout: subscriptionTimeout,
	Transport: &http.Transport{
		DialContext:            dialPublicSubscription,
		MaxResponseHeaderBytes: 32 << 10,
		MaxIdleConns:           16,
		IdleConnTimeout:        30 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func parseSubscriptionSourceURL(raw string) (*url.URL, string, error) {
	if len(raw) > 2048 || strings.Contains(raw, "#") {
		return nil, "", errInvalidSourceURL
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || !validNodeHost(u.Hostname()) {
		return nil, "", errInvalidSourceURL
	}
	port := u.Port()
	if port != "" && !validNodePort(port) {
		return nil, "", errInvalidSourceURL
	}
	if port != "" {
		number, _ := strconv.Atoi(port)
		port = strconv.Itoa(number)
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicSubscriptionIP(ip) {
			return nil, "", errUnsafeSourceAddress
		}
		host = ip.Unmap().String()
	}
	u.Host = host
	if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if port != "" && port != "443" {
		u.Host = net.JoinHostPort(host, port)
	}
	index := strings.LastIndex(u.Path, "/hui/")
	if index < 0 || path.Clean(u.Path) != u.Path || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return nil, "", errInvalidSourceURL
	}
	webContext, credential := u.Path[:index], u.Path[index+len("/hui/"):]
	credential, tokenURL := strings.CutPrefix(credential, "sub/")
	if credential == "" || strings.Contains(credential, "/") {
		return nil, "", errInvalidSourceURL
	}
	prefix := &url.URL{Path: webContext + "/hui/"}
	if tokenURL {
		u.RawPath = prefix.EscapedPath() + "sub/" + url.PathEscape(credential)
	} else {
		// Legacy h-ui decodes the connection password using query escaping.
		u.RawPath = prefix.EscapedPath() + url.QueryEscape(credential)
	}
	return u, webContext, nil
}

var blockedSubscriptionNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicSubscriptionIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, network := range blockedSubscriptionNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

func dialPublicSubscription(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errUnsafeSourceAddress
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, errSourceFetch
	}
	for _, ip := range addresses {
		if !publicSubscriptionIP(ip) {
			return nil, errUnsafeSourceAddress
		}
	}
	var dialer net.Dialer
	for _, ip := range addresses {
		// Dial the checked address directly, retaining the HTTPS request hostname for TLS.
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errSourceFetch
}

func fetchSubscriptionNodes(ctx context.Context, source *url.URL) ([]bo.Hysteria2, error) {
	ctx, cancel := context.WithTimeout(ctx, subscriptionTimeout)
	defer cancel()
	select {
	case subscriptionFetchSlots <- struct{}{}:
		defer func() { <-subscriptionFetchSlots }()
	case <-ctx.Done():
		return nil, errSourceFetch
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.String(), nil)
	if err != nil {
		return nil, errInvalidSourceURL
	}
	req.Header.Set("User-Agent", "h-ui subscription sync (Clash)")
	req.Header.Set(SubscriptionLocalOnlyHeader, "1")
	resp, err := subscriptionHTTPClient.Do(req)
	if err != nil {
		if errors.Is(err, errUnsafeSourceAddress) {
			return nil, errUnsafeSourceAddress
		}
		return nil, errSourceFetch
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return nil, errSourceDenied
	case http.StatusOK:
	default:
		return nil, errSourceFetch
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionSize+1))
	if err != nil || len(body) > maxSubscriptionSize {
		return nil, errSourceFetch
	}
	var upstreamError struct {
		Type    string
		Message string
	}
	if json.Unmarshal(body, &upstreamError) == nil && upstreamError.Type == "no" {
		switch upstreamError.Message {
		case constant.WrongPassword, constant.UnauthorizedError, constant.ForbiddenError,
			"this account has been disabled", "connection password is empty",
			"set a connection password different from the administrator login password before sharing":
			return nil, errSourceDenied
		}
		return nil, errSourceFetch
	}
	return parseSubscriptionNodes(body)
}

func parseSubscriptionNodes(body []byte) ([]bo.Hysteria2, error) {
	var config struct {
		Proxies []yaml.Node `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(body, &config); err != nil || len(config.Proxies) > 100 {
		return nil, errInvalidSourceNodes
	}
	nodes := make([]bo.Hysteria2, 0, len(config.Proxies))
	seen := make(map[bo.Hysteria2]bool)
	for _, proxy := range config.Proxies {
		var header struct{ Type string }
		if err := proxy.Decode(&header); err != nil {
			return nil, errInvalidSourceNodes
		}
		if header.Type != "hysteria2" {
			continue
		}
		var node bo.Hysteria2
		if err := proxy.Decode(&node); err != nil {
			return nil, errInvalidSourceNodes
		}
		node.Server = strings.Trim(strings.TrimSpace(node.Server), "[]")
		node.Name = strings.TrimSpace(node.Name)
		if !validNodeHost(node.Server) || !validNodePort(node.Port) || node.Password == "" ||
			!validNodePorts(node.Ports) || (node.Sni != "" && !validNodeHost(node.Sni)) ||
			(node.Obfs != "" && (node.Obfs != "salamander" || node.ObfsPassword == "")) ||
			strings.IndexFunc(node.Name, unicode.IsControl) >= 0 || len(node.Name) > 255 {
			return nil, errInvalidSourceNodes
		}
		key := subscriptionNodeKey(node)
		if seen[key] {
			continue
		}
		seen[key] = true
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 || len(nodes) > maxNodesPerSource {
		return nil, errInvalidSourceNodes
	}
	return nodes, nil
}

func validNodeHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func validNodePort(port string) bool {
	value, err := strconv.ParseUint(port, 10, 16)
	return err == nil && value > 0
}

func validNodePorts(ports string) bool {
	if ports == "" {
		return true
	}
	for _, part := range strings.Split(ports, ",") {
		first, last, ranged := strings.Cut(part, "-")
		if !validNodePort(first) || (ranged && !validNodePort(last)) {
			return false
		}
		if ranged {
			start, _ := strconv.Atoi(first)
			end, _ := strconv.Atoi(last)
			if start > end {
				return false
			}
		}
	}
	return true
}
