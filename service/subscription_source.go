package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sirupsen/logrus"
	"h-ui/dao"
	"h-ui/model/bo"
	"h-ui/model/constant"
	"h-ui/model/entity"
)

const (
	subscriptionRefreshInterval = 15 * time.Minute
	subscriptionCacheLifetime   = 24 * time.Hour
	maxSourcesPerAccount        = 10
	sourceReady                 = "ready"
	sourceStale                 = "stale"
	sourceUnavailable           = "unavailable"
	sourceDenied                = "denied"
)

type SubscriptionSourceView struct {
	ID            int64                  `json:"id"`
	Name          string                 `json:"name"`
	Host          string                 `json:"host"`
	Status        string                 `json:"status"`
	NodeCount     int                    `json:"nodeCount"`
	LastSuccessAt int64                  `json:"lastSuccessAt"`
	Nodes         []SubscriptionNodeView `json:"nodes"`
}

type SubscriptionNodeView struct {
	Name   string `json:"name"`
	Server string `json:"server"`
	Port   string `json:"port"`
	Ports  string `json:"ports,omitempty"`
}

type SubscriptionNodeManagementView struct {
	LocalNode *SubscriptionNodeView    `json:"localNode"`
	Sources   []SubscriptionSourceView `json:"sources"`
}

var subscriptionRefreshJob sync.Mutex

func ListSubscriptionSources(accountID int64) ([]SubscriptionSourceView, error) {
	if _, err := GetAccount(accountID); err != nil {
		return nil, err
	}
	sources, err := dao.ListSubscriptionSources(accountID)
	if err != nil {
		return nil, err
	}
	views := make([]SubscriptionSourceView, 0, len(sources))
	now := time.Now()
	for _, source := range sources {
		views = append(views, subscriptionSourceView(source, now))
	}
	return views, nil
}

func GetSubscriptionNodeManagement(accountID int64, panelHost string) (SubscriptionNodeManagementView, error) {
	sources, err := ListSubscriptionSources(accountID)
	if err != nil {
		return SubscriptionNodeManagementView{}, err
	}
	view := SubscriptionNodeManagementView{Sources: sources}
	if config, err := GetHysteria2Config(); err == nil {
		if node, err := localSubscriptionNode(config, "", panelHost); err == nil {
			local := subscriptionNodeView(node)
			view.LocalNode = &local
		}
	}
	return view, nil
}

func SaveSubscriptionSource(ctx context.Context, accountID, sourceID int64, name, rawURL, panelHost string) (SubscriptionSourceView, error) {
	account, err := GetAccount(accountID)
	if err != nil {
		return SubscriptionSourceView{}, err
	}
	source := entity.SubscriptionSource{AccountID: accountID, Revision: 1}
	if sourceID != 0 {
		current, err := dao.GetSubscriptionSource(accountID, sourceID)
		if err != nil {
			return SubscriptionSourceView{}, err
		}
		source = current
	}
	link, webContext, err := parseSubscriptionSourceURL(rawURL)
	if err != nil {
		return SubscriptionSourceView{}, err
	}
	if err := checkSubscriptionSourceOrigin(link, webContext, panelHost); err != nil {
		return SubscriptionSourceView{}, err
	}
	if err := dao.CheckSubscriptionSourceURL(accountID, sourceID, link.String()); err != nil {
		return SubscriptionSourceView{}, err
	}
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return SubscriptionSourceView{}, errors.New("subscription source name must be at most 64 characters")
	}
	if name == "" {
		name = link.Hostname()
	}
	nodes, err := fetchSubscriptionNodes(ctx, link)
	if err != nil {
		return SubscriptionSourceView{}, err
	}
	if len(nodes) == 1 && account.ConPass != nil {
		if config, err := GetHysteria2Config(); err == nil {
			local, err := localSubscriptionNode(config, *account.ConPass, panelHost)
			if err == nil && subscriptionNodeKey(local) == subscriptionNodeKey(nodes[0]) {
				return SubscriptionSourceView{}, errSelfSubscription
			}
		}
	}
	source.Name, source.URL = name, link.String()
	if err := saveFetchedSubscriptionNodes(&source, nodes, time.Now()); err != nil {
		return SubscriptionSourceView{}, err
	}
	if source.ID == 0 {
		err = dao.CreateSubscriptionSource(&source, maxSourcesPerAccount)
	} else {
		err = dao.UpdateSubscriptionSource(source)
	}
	if err != nil {
		return SubscriptionSourceView{}, err
	}
	return subscriptionSourceView(source, time.Now()), nil
}

func checkSubscriptionSourceOrigin(link *url.URL, webContext, panelHost string) error {
	panel := &url.URL{Host: panelHost}
	port := panel.Port()
	if port == "443" {
		port = ""
	}
	if !strings.EqualFold(strings.TrimSuffix(link.Hostname(), "."), strings.TrimSuffix(panel.Hostname(), ".")) ||
		link.Port() != port {
		return nil
	}
	config, err := GetConfig(constant.HUIWebContext)
	if err != nil {
		return err
	}
	if config.Value != nil && webContext == strings.TrimRight(*config.Value, "/") {
		return errSelfSubscription
	}
	return nil
}

func DeleteSubscriptionSource(accountID, sourceID int64) error {
	return dao.DeleteSubscriptionSource(accountID, sourceID)
}

func RefreshSubscriptionSource(ctx context.Context, accountID, sourceID int64) (SubscriptionSourceView, error) {
	source, err := dao.GetSubscriptionSource(accountID, sourceID)
	if err != nil {
		return SubscriptionSourceView{}, err
	}
	return refreshSubscriptionSource(ctx, source)
}

func refreshSubscriptionSource(ctx context.Context, source entity.SubscriptionSource) (SubscriptionSourceView, error) {
	link, _, err := parseSubscriptionSourceURL(source.URL)
	var nodes []bo.Hysteria2
	if err == nil {
		nodes, err = fetchSubscriptionNodes(ctx, link)
	}
	if ctx.Err() != nil {
		return SubscriptionSourceView{}, ctx.Err()
	}
	now := time.Now()
	source.LastAttemptAt = now.UnixMilli()
	switch {
	case err == nil:
		if err := saveFetchedSubscriptionNodes(&source, nodes, now); err != nil {
			return SubscriptionSourceView{}, err
		}
	case errors.Is(err, errSourceDenied):
		source.Status, source.Snapshot = sourceDenied, ""
	case len(usableSubscriptionNodes(source, now)) > 0:
		source.Status = sourceStale
	default:
		source.Status = sourceUnavailable
	}
	if err := dao.UpdateSubscriptionSource(source); err != nil {
		return SubscriptionSourceView{}, err
	}
	return subscriptionSourceView(source, now), nil
}

func saveFetchedSubscriptionNodes(source *entity.SubscriptionSource, nodes []bo.Hysteria2, now time.Time) error {
	snapshot, err := json.Marshal(nodes)
	if err != nil {
		return errors.New(constant.SysError)
	}
	source.Status = sourceReady
	source.Snapshot = string(snapshot)
	source.LastSuccessAt = now.UnixMilli()
	source.LastAttemptAt = now.UnixMilli()
	return nil
}

func usableSubscriptionNodes(source entity.SubscriptionSource, now time.Time) []bo.Hysteria2 {
	if source.Snapshot == "" || source.LastSuccessAt <= now.Add(-subscriptionCacheLifetime).UnixMilli() {
		return nil
	}
	var nodes []bo.Hysteria2
	if json.Unmarshal([]byte(source.Snapshot), &nodes) != nil {
		return nil
	}
	return nodes
}

func subscriptionSourceView(source entity.SubscriptionSource, now time.Time) SubscriptionSourceView {
	nodes := usableSubscriptionNodes(source, now)
	view := SubscriptionSourceView{
		ID: source.ID, Name: source.Name, Status: source.Status, LastSuccessAt: source.LastSuccessAt,
		NodeCount: len(nodes), Nodes: make([]SubscriptionNodeView, 0, len(nodes)),
	}
	for _, node := range nodes {
		view.Nodes = append(view.Nodes, subscriptionNodeView(node))
	}
	if link, err := url.Parse(source.URL); err == nil {
		view.Host = link.Host
	}
	if view.NodeCount == 0 && view.Status != sourceDenied {
		view.Status = sourceUnavailable
	}
	return view
}

func subscriptionNodeView(node bo.Hysteria2) SubscriptionNodeView {
	return SubscriptionNodeView{Name: subscriptionNodeName(node), Server: node.Server, Port: node.Port, Ports: node.Ports}
}

func RefreshDueSubscriptionSources() {
	if !subscriptionRefreshJob.TryLock() {
		return
	}
	defer subscriptionRefreshJob.Unlock()
	sources, err := dao.ListDueSubscriptionSources(time.Now().Add(-subscriptionRefreshInterval).UnixMilli())
	if err != nil {
		logrus.Warn("could not load subscription sources for refresh")
		return
	}
	var workers sync.WaitGroup
	jobs := make(chan entity.SubscriptionSource)
	for worker := 0; worker < cap(subscriptionFetchSlots) && worker < len(sources); worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for source := range jobs {
				_, err := refreshSubscriptionSource(context.Background(), source)
				if err != nil && !errors.Is(err, dao.ErrSubscriptionSourceConflict) {
					logrus.WithField("sourceID", source.ID).Warn("could not save subscription source refresh")
				}
			}
		}()
	}
	for _, source := range sources {
		jobs <- source
	}
	close(jobs)
	workers.Wait()
}
