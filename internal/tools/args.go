package tools

import (
	"fmt"
	"strconv"
	"strings"
)

// A CLI wrapper passes every flag as a string: `zcapture -p 12345 -d 3` sends
// {"pid":"12345","delay":"3"}, while an MCP client sends numbers. Reading a
// number with a bare type assertion — `args["pid"].(float64)` — therefore yields
// 0 and no error, and the capture silently aimed at the wrong window. These
// helpers take either shape, and say so when the value is neither.

// argStr returns a string parameter, whether the caller sent one, and an error
// when it sent something that is not a string.
func strArg(args map[string]any, key string) (string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("%s must be text, got %s (%v)", key, jsonKind(v), v)
	}
	return s, true, nil
}

// argNum returns a numeric parameter. A wrapper's string is parsed, so "3", "3.5"
// and 3 all mean the number.
func numArg(args map[string]any, key string) (float64, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch n := v.(type) {
	case float64:
		return n, true, nil
	case int:
		return float64(n), true, nil
	case bool:
		return 0, false, fmt.Errorf("%s must be a number, got %v", key, n)
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false, fmt.Errorf("%s must be a number, got %q", key, n)
		}
		return f, true, nil
	default:
		return 0, false, fmt.Errorf("%s must be a number, got %s (%v)", key, jsonKind(v), v)
	}
}

// argBool accepts true/false, a JSON bool and the strings a shell wrapper sends
// ("true", "1", "yes" / "false", "0", "no", "").
func boolArg(args map[string]any, key string) (bool, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false, nil
	}
	switch b := v.(type) {
	case bool:
		return b, true, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(b)) {
		case "":
			return false, false, nil
		case "true", "1", "yes", "y", "on":
			return true, true, nil
		case "false", "0", "no", "n", "off":
			return false, true, nil
		}
		return false, false, fmt.Errorf("%s must be true or false, got %q", key, b)
	default:
		return false, false, fmt.Errorf("%s must be true or false, got %s (%v)", key, jsonKind(v), v)
	}
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "text"
	case bool:
		return "true/false"
	case float64, int, int64:
		return "number"
	case []any:
		return "list"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}
