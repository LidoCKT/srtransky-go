package util

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const DefaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/74.0.3729.169 Safari/537.36"

// GoneStatus reports HTTP codes that mean a live segment or playlist is permanently gone.
func GoneStatus(status int) bool {
	return status == 403 || status == 404 || status == 410
}

func Basename(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		s := strings.Split(rawURL, "?")[0]
		parts := strings.Split(s, "/")
		return parts[len(parts)-1]
	}
	p := strings.TrimRight(u.Path, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func Pad6(n int) string {
	return fmt.Sprintf("%06d", n)
}

// FormatRanges compresses numbers into "#1-#3、#7" style ranges.
func FormatRanges(numbers []int, maxRanges int) string {
	if maxRanges <= 0 {
		maxRanges = 8
	}
	if len(numbers) == 0 {
		return "无"
	}
	seen := make(map[int]struct{}, len(numbers))
	values := make([]int, 0, len(numbers))
	for _, n := range numbers {
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		values = append(values, n)
	}
	sort.Ints(values)

	type span struct{ a, b int }
	ranges := []span{{values[0], values[0]}}
	for _, v := range values[1:] {
		last := &ranges[len(ranges)-1]
		if v == last.b+1 {
			last.b = v
			continue
		}
		ranges = append(ranges, span{v, v})
	}

	shown := ranges
	if len(shown) > maxRanges {
		shown = shown[:maxRanges]
	}
	parts := make([]string, 0, len(shown))
	for _, r := range shown {
		if r.a == r.b {
			parts = append(parts, fmt.Sprintf("#%d", r.a))
		} else {
			parts = append(parts, fmt.Sprintf("#%d-#%d", r.a, r.b))
		}
	}
	text := strings.Join(parts, "、")
	if len(ranges) > maxRanges {
		text += fmt.Sprintf(" 等 %d 段", len(ranges))
	}
	return text
}

// Which locates an executable on PATH.
func Which(cmd string) string {
	if cmd == "" {
		return ""
	}
	if strings.ContainsAny(cmd, `/\`) {
		if st, err := os.Stat(cmd); err == nil && !st.IsDir() {
			return cmd
		}
		return ""
	}

	pathEnv := os.Getenv("PATH")
	dirs := filepath.SplitList(pathEnv)
	var names []string
	if runtime.GOOS == "windows" {
		exts := strings.Split(os.Getenv("PATHEXT"), ";")
		if len(exts) == 0 || (len(exts) == 1 && exts[0] == "") {
			exts = []string{".COM", ".EXE", ".BAT", ".CMD"}
		}
		hasExt := filepath.Ext(cmd) != ""
		if hasExt {
			names = []string{cmd}
		} else {
			for _, e := range exts {
				e = strings.TrimSpace(e)
				if e == "" {
					continue
				}
				names = append(names, cmd+e)
			}
		}
	} else {
		names = []string{cmd}
	}

	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, name := range names {
			full := filepath.Join(dir, name)
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				return full
			}
		}
	}
	return ""
}

// LookPath is Which, falling back to exec.LookPath.
func LookPath(cmd string) string {
	if found := Which(cmd); found != "" {
		return found
	}
	if p, err := exec.LookPath(cmd); err == nil {
		return p
	}
	return ""
}
