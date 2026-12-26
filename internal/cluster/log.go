package cluster

import (
	"errors"
	"net"
	"net/http"
	"os"
	"sync/atomic"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// The embedded serving loops report even an intentional listener close as
// an error. Suppress only those errors during our own shutdown.
type serverLog struct {
	zapcore.Core
	closing *atomic.Bool
}

func (s serverLog) With(fields []zapcore.Field) zapcore.Core {
	return serverLog{s.Core.With(fields), s.closing}
}
func (s serverLog) Check(e zapcore.Entry, c *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if s.Enabled(e.Level) {
		return c.AddCore(e, s)
	}
	return c
}
func (s serverLog) Write(e zapcore.Entry, fields []zapcore.Field) error {
	if s.closing.Load() && e.Level == zapcore.ErrorLevel {
		for _, f := range fields {
			if err, ok := f.Interface.(error); ok && (errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed)) {
				return nil
			}
		}
	}
	return s.Core.Write(e, fields)
}
func (s *Store) logger() *zap.Logger {
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.Lock(os.Stderr), zap.ErrorLevel)
	return zap.New(serverLog{core, &s.closing})
}
