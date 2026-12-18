package logger

import (
	"os"
	"path/filepath"
	"rapid-bridge/domain/port"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

type zapLogger struct {
	logger *zap.SugaredLogger
}

// CustomTimeEncoder formats time in a human-readable format.
func CustomTimeEncoder(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
	enc.AppendString(t.Format(time.RFC3339)) // You can change the format if needed
}

// Options choose where a logger writes.
type Options struct {
	// File, when set, receives the log instead of the console, rotated at
	// 10 MB with 5 old files kept. A Windows service has no console.
	File string
	// Stacktraces adds a stack trace to each error. The server keeps them;
	// the CLI leaves them out so a failed command prints one clear line.
	Stacktraces bool
}

func NewZapLogger(opts Options) (port.Logger, error) {
	if opts.File != "" {
		if err := os.MkdirAll(filepath.Dir(opts.File), 0o755); err != nil {
			return nil, err
		}
		file := &lumberjack.Logger{Filename: opts.File, MaxSize: 10, MaxBackups: 5}
		enc := zap.NewProductionEncoderConfig()
		enc.EncodeTime = CustomTimeEncoder
		enc.EncodeLevel = zapcore.CapitalLevelEncoder // no colour codes in a file
		core := zapcore.NewCore(zapcore.NewConsoleEncoder(enc), zapcore.AddSync(file), zap.InfoLevel)
		zopts := []zap.Option{zap.AddCaller(), zap.AddCallerSkip(1)}
		if opts.Stacktraces {
			zopts = append(zopts, zap.AddStacktrace(zap.ErrorLevel))
		}
		return &zapLogger{logger: zap.New(core, zopts...).Sugar()}, nil
	}

	config := zap.NewProductionConfig()
	config.Encoding = "console"
	config.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	config.EncoderConfig.EncodeTime = CustomTimeEncoder
	config.DisableStacktrace = !opts.Stacktraces
	logger, err := config.Build(zap.AddCallerSkip(1))
	if err != nil {
		return nil, err
	}

	sugar := logger.Sugar()

	return &zapLogger{
		logger: sugar,
	}, nil
}

func (l *zapLogger) Debug(msg string, fields ...interface{}) {
	l.logger.Debugw(msg, fields...)
}

func (l *zapLogger) Info(msg string, fields ...interface{}) {
	l.logger.Infow(msg, fields...)
}

func (l *zapLogger) Warn(msg string, fields ...interface{}) {
	l.logger.Warnw(msg, fields...)
}

func (l *zapLogger) Error(msg string, fields ...interface{}) {
	l.logger.Errorw(msg, fields...)
}

func (l *zapLogger) Panic(msg string, fields ...interface{}) {
	l.logger.Panicw(msg, fields...)
}

func (l *zapLogger) Fatal(msg string, fields ...interface{}) {
	l.logger.Fatalw(msg, fields...)
}

func (l *zapLogger) Sync() error {
	return l.logger.Sync()
}
