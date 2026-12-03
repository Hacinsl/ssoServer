package logger

import (
	"fmt"
	"log"
	"os"
)

const (
	LevelError int = 1 // 仅输出错误
	LevelWarn  int = 2 // 输出错误与警告
	LevelInfo  int = 3 // 输出错误、警告与信息
	LevelDebug int = 4 // 输出全部日志
)

var (
	std   = log.New(os.Stderr, "", log.LstdFlags)
	Level = LevelWarn
)

// Error 无条件输出。
func Error(format string, args ...any) { output(LevelError, "ERROR", format, args...) }

// Warn 在 Level >= LevelWarn 时输出。
func Warn(format string, args ...any) { output(LevelWarn, "WARN", format, args...) }

// Info 在 Level >= LevelInfo 时输出。
func Info(format string, args ...any) { output(LevelInfo, "INFO", format, args...) }

// Debug 在 Level >= LevelDebug 时输出。
func Debug(format string, args ...any) { output(LevelDebug, "DEBUG", format, args...) }

func output(min int, tag, format string, args ...any) {
	if Level < min {
		return
	}
	// 3 层：output → Error/Warn/Info/Debug → 调用者
	std.Output(3, "[ssoServer "+tag+"] "+fmt.Sprintf(format, args...))
}
