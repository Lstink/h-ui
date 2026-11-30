package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"gopkg.in/natefinch/lumberjack.v2"
	"h-ui/model/constant"
	"strings"
	"time"
)

func InitLog() {
	logrus.SetOutput(&lumberjack.Logger{
		Filename:   constant.SystemLogPath,
		MaxSize:    1,
		MaxBackups: 2,
		MaxAge:     30,
		Compress:   true,
		LocalTime:  true,
	})
	logrus.SetFormatter(&logrus.JSONFormatter{TimestampFormat: "2006-01-02 15:04:05"})
	logrus.SetLevel(logrus.WarnLevel)
}

func LogHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()
		endTime := time.Now()
		statusCode := c.Writer.Status()
		latencyTime := endTime.Sub(startTime)
		clientIP := c.ClientIP()
		reqMethod := c.Request.Method
		reqUri := c.Request.RequestURI
		if isSubscriptionRoute(c.FullPath()) {
			reqUri = c.FullPath()
		}

		logrus.WithFields(logrus.Fields{
			"statusCode":  statusCode,
			"latencyTime": latencyTime,
			"clientIP":    clientIP,
			"reqMethod":   reqMethod,
			"reqUri":      reqUri,
		}).Info()
		c.Next()
	}
}

func AccessLogHandler() gin.HandlerFunc {
	logger := gin.Logger()
	return func(c *gin.Context) {
		if isSubscriptionRoute(c.FullPath()) {
			c.Next()
			return
		}
		logger(c)
	}
}

func isSubscriptionRoute(route string) bool {
	return strings.HasSuffix(route, "/hui/sub/:token") || strings.HasSuffix(route, "/hui/:conPass")
}
