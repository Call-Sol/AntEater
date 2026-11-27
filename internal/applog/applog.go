package applog

import (
	"encoding/json"
	"log"
	"os"
	"time"
)

func init() {
	log.SetOutput(os.Stdout)
	log.SetFlags(0)
}

func Info(msg string, kv ...any)  { emit("info", msg, kv) }
func Warn(msg string, kv ...any)  { emit("warn", msg, kv) }
func Error(msg string, kv ...any) { emit("error", msg, kv) }

func emit(level, msg string, kv []any) {
	m := map[string]any{
		"t":     time.Now().UTC().Format(time.RFC3339Nano),
		"level": level,
		"msg":   msg,
	}
	for i := 0; i+1 < len(kv); i += 2 {
		k, ok := kv[i].(string)
		if !ok {
			continue
		}
		m[k] = kv[i+1]
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	log.Println(string(b))
}
