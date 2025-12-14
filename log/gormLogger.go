package log

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/utils"
)

type slogGormLogger struct {
	slogger       *slog.Logger
	level         slog.Level
	slowThreshold time.Duration
}

// NewSlogGormLogger は新しいカスタムロガーのインスタンスを生成します
func NewSlogGormLogger(slogger *slog.Logger, level slog.Level, slowThreshold time.Duration) logger.Interface {
	return &slogGormLogger{
		slogger:       slogger,
		level:         level,
		slowThreshold: slowThreshold,
	}
}

func (l *slogGormLogger) LogMode(level logger.LogLevel) logger.Interface {
	// GORMのLogLevelからslogのLevelに変換するロジックが必要であればここに追加
	newlogger := *l
	return &newlogger
}

func (l *slogGormLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	l.slogger.InfoContext(ctx, msg, data...)
}

func (l *slogGormLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	l.slogger.WarnContext(ctx, msg, data...)
}

func (l *slogGormLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	l.slogger.ErrorContext(ctx, msg, data...)
}

// Trace メソッドで slogger の Context対応メソッドを呼び出すのが核心部分です
func (l *slogGormLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	// ログレベルが不十分な場合は何もしない
	if l.level > slog.LevelDebug {
		return
	}

	elapsed := time.Since(begin)
	sql, rows := fc()

	// ログに含める属性(attributes)を作成
	attrs := []slog.Attr{
		slog.String("file", utils.FileWithLineNum()),
		slog.String("latency", elapsed.String()),
		slog.String("sql", sql),
		slog.Int64("rows", rows),
	}

	switch {
	// エラーが存在する場合（レコードが見つからないエラーは除く）
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		attrs = append(attrs, slog.String("err", err.Error()))
		l.slogger.LogAttrs(ctx, slog.LevelError, "gorm query error", attrs...)
	// スロークエリの場合
	case elapsed > l.slowThreshold && l.slowThreshold != 0:
		slowLog := fmt.Sprintf("SLOW SQL >= %v", l.slowThreshold)
		attrs = append(attrs, slog.String("slow_log", slowLog))
		l.slogger.LogAttrs(ctx, slog.LevelWarn, "gorm slow query", attrs...)
	// 通常のクエリの場合
	default:
		l.slogger.LogAttrs(ctx, slog.LevelDebug, "gorm query", attrs...)
	}
}
