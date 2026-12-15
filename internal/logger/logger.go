package logger

import (
	"os"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

// L is the shared application logger.
var L = logrus.New()

// Init configures L from LOG_FORMAT (text|json) and LOG_LEVEL.
func Init() {
	L.SetOutput(os.Stdout)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LOG_FORMAT")), "json") {
		L.SetFormatter(&logrus.JSONFormatter{TimestampFormat: time.RFC3339})
	} else {
		L.SetFormatter(&logrus.TextFormatter{FullTimestamp: true, TimestampFormat: time.DateTime})
	}
	level, err := logrus.ParseLevel(strings.TrimSpace(os.Getenv("LOG_LEVEL")))
	if err != nil {
		level = logrus.InfoLevel
	}
	L.SetLevel(level)
}

func WithComponent(component string) *logrus.Entry {
	return L.WithField("component", component)
}
