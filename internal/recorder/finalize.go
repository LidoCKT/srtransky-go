package recorder

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"srtransky/internal/util"
	"strconv"
	"strings"
)

func (r *Recorder) finalize() ([]string, string, error) {
	entries, err := os.ReadDir(r.opts.Outdir)
	if err != nil {
		return nil, r.opts.Outdir, err
	}
	var allFiles []string
	for _, ent := range entries {
		name := ent.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if mediaExts[ext] && !strings.HasPrefix(name, "merged") {
			allFiles = append(allFiles, name)
		}
	}
	sort.Strings(allFiles)

	bySeq := map[int][]string{}
	re := regexp.MustCompile(`^(\d{6})_`)
	for _, name := range allFiles {
		m := re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		seq, _ := strconv.Atoi(m[1])
		bySeq[seq] = append(bySeq[seq], name)
	}
	excluded := map[string]struct{}{}
	for seq, choices := range bySeq {
		if len(choices) <= 1 {
			continue
		}
		preferred := r.downloaded[seq]
		keep := choices[0]
		for _, name := range choices {
			if name == preferred {
				keep = preferred
				break
			}
		}
		for _, name := range choices {
			if name != keep {
				excluded[name] = struct{}{}
			}
		}
		r.log(fmt.Sprintf("[!] 序号 #%d 有 %d 个分片，合并采用: %s", seq, len(choices), keep))
	}
	var files []string
	for _, name := range allFiles {
		if _, skip := excluded[name]; !skip {
			files = append(files, name)
		}
	}
	if len(excluded) > 0 {
		r.log(fmt.Sprintf("已为合并排除 %d 个重复序号文件（原文件保留不删除）", len(excluded)))
	}
	abs, _ := filepath.Abs(r.opts.Outdir)
	r.log(fmt.Sprintf("输出目录共有 %d 个分片，合并使用 %d 个: %s", len(allFiles), len(files), abs))
	if len(files) == 0 {
		return nil, r.opts.Outdir, nil
	}

	var seqs []int
	for _, f := range files {
		m := re.FindStringSubmatch(f)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		seqs = append(seqs, n)
	}
	sort.Ints(seqs)
	if len(seqs) > 0 {
		have := map[int]struct{}{}
		for _, n := range seqs {
			have[n] = struct{}{}
		}
		var missing []int
		for n := seqs[0]; n <= seqs[len(seqs)-1]; n++ {
			if _, ok := have[n]; !ok {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			r.log(fmt.Sprintf("[!] 缺块 %d 个: %s", len(missing), util.FormatRanges(missing, 999)))
			r.log("    （多为已过期或直播信号中断；缺块时段无法挽回）")
		} else {
			r.log(fmt.Sprintf("[+] 分片连续 (#%d ~ #%d)，无缺块。", seqs[0], seqs[len(seqs)-1]))
		}
	}
	return files, r.opts.Outdir, nil
}
