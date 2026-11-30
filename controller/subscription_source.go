package controller

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"h-ui/model/constant"
	"h-ui/model/vo"
	"h-ui/service"
)

func subscriptionSourceIDs(c *gin.Context) (int64, int64, bool) {
	c.Header("Cache-Control", "no-store")
	accountID, err := strconv.ParseInt(c.Param("accountID"), 10, 64)
	if err != nil || accountID <= 0 {
		vo.Fail(constant.InvalidError, c)
		return 0, 0, false
	}
	if c.Param("sourceID") == "" {
		return accountID, 0, true
	}
	sourceID, err := strconv.ParseInt(c.Param("sourceID"), 10, 64)
	if err != nil || sourceID <= 0 {
		vo.Fail(constant.InvalidError, c)
		return 0, 0, false
	}
	return accountID, sourceID, true
}

func ListSubscriptionSources(c *gin.Context) {
	accountID, _, ok := subscriptionSourceIDs(c)
	if !ok {
		return
	}
	sources, err := service.ListSubscriptionSources(accountID)
	if err != nil {
		vo.Fail(err.Error(), c)
		return
	}
	vo.Success(sources, c)
}

func GetSubscriptionNodeManagement(c *gin.Context) {
	accountID, _, ok := subscriptionSourceIDs(c)
	if !ok {
		return
	}
	view, err := service.GetSubscriptionNodeManagement(accountID, c.Request.Host)
	if err != nil {
		vo.Fail(err.Error(), c)
		return
	}
	vo.Success(view, c)
}

func SaveSubscriptionSource(c *gin.Context) {
	accountID, sourceID, ok := subscriptionSourceIDs(c)
	if !ok {
		return
	}
	var data struct {
		Name string `json:"name"`
		URL  string `json:"url" binding:"required"`
	}
	if err := c.ShouldBindJSON(&data); err != nil {
		vo.Fail(constant.InvalidError, c)
		return
	}
	source, err := service.SaveSubscriptionSource(c.Request.Context(), accountID, sourceID, data.Name, data.URL, c.Request.Host)
	if err != nil {
		vo.Fail(err.Error(), c)
		return
	}
	vo.Success(source, c)
}

func RefreshSubscriptionSource(c *gin.Context) {
	accountID, sourceID, ok := subscriptionSourceIDs(c)
	if !ok {
		return
	}
	source, err := service.RefreshSubscriptionSource(c.Request.Context(), accountID, sourceID)
	if err != nil {
		vo.Fail(err.Error(), c)
		return
	}
	vo.Success(source, c)
}

func DeleteSubscriptionSource(c *gin.Context) {
	accountID, sourceID, ok := subscriptionSourceIDs(c)
	if !ok {
		return
	}
	if err := service.DeleteSubscriptionSource(accountID, sourceID); err != nil {
		vo.Fail(err.Error(), c)
		return
	}
	vo.Success(nil, c)
}
