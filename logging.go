package outscalevault

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/outscale/goutils/sdk/sanitize"
	osclogger "github.com/outscale/osc-sdk-go/v3/pkg/logger"
)

type apiLogger struct {
	logger hclog.Logger
}

var _ osclogger.Logger = (*apiLogger)(nil)

func marshalRedacted(value any) ([]byte, error) {
	return json.Marshal(sanitize.Sanitize(value))
}

func (l *apiLogger) Request(ctx context.Context, req any) {
	jsonBody, err := marshalRedacted(req)
	if err != nil {
		l.logger.Error("marchalRedacted", "error :", err.Error())
		return
	}
	l.logger.Debug("Request", "body", string(jsonBody))
}

func (l *apiLogger) Response(ctx context.Context, resp any) {
	jsonBody, err := marshalRedacted(resp)
	if err != nil {
		l.logger.Error("marshalRedacted", "error :", err.Error())
		return
	}
	l.logger.Debug("Response", "body", string(jsonBody))
}

func (l *apiLogger) RequestHttp(ctx context.Context, req *http.Request) {
	l.logger.Debug("HTTP request",
		"method", req.Method,
		"url", req.URL.String(),
	)
}

func (l *apiLogger) ResponseHttp(ctx context.Context, resp *http.Response, d time.Duration) {
	l.logger.Debug("HTTP response",
		"status_code", resp.StatusCode,
		"duration", d.String(),
	)
}

func (l *apiLogger) Error(ctx context.Context, err error) {
	l.logger.Error("SDK error", "error", err)
}
