package recorder

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"srtransky/internal/util"
)

// MergeWithFFmpeg concatenates segment files losslessly.
func MergeWithFFmpeg(outdir string, files []string, output string, log func(string)) bool {
	if log == nil {
		log = func(string) {}
	}
	ffmpeg := util.LookPath("ffmpeg")
	if ffmpeg == "" {
		abs, _ := filepath.Abs(outdir)
		log("[!] 未找到 ffmpeg，无法合并。分片已保存在: " + abs)
		return false
	}
	listfile := filepath.Join(outdir, "_concat_list.txt")
	var b strings.Builder
	for i, f := range files {
		if i > 0 {
			b.WriteByte('\n')
		}
		escaped := strings.ReplaceAll(f, `'`, `'\''`)
		b.WriteString("file '")
		b.WriteString(escaped)
		b.WriteString("'")
	}
	if err := os.WriteFile(listfile, []byte(b.String()), 0o644); err != nil {
		log("[!] 无法写入合并列表: " + err.Error())
		return false
	}
	args := []string{"-y", "-f", "concat", "-safe", "0", "-i", listfile, "-c", "copy"}
	if regexp.MustCompile(`(?i)\.(mp4|m4v|mov)$`).MatchString(output) {
		args = append(args, "-bsf:a", "aac_adtstoasc")
	}
	args = append(args, output)
	log("[*] 执行合并: " + ffmpeg + " " + strings.Join(args, " "))
	cmd := exec.Command(ffmpeg, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}
