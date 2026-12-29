package recorder

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"srtransky/internal/util"
	"strconv"
)

func (r *Recorder) collectSaved() map[int]struct{} {
	seqs := map[int]struct{}{}
	names, err := os.ReadDir(r.opts.Outdir)
	if err != nil {
		return seqs
	}
	re := regexp.MustCompile(`^(\d{6})_`)
	for _, ent := range names {
		m := re.FindStringSubmatch(ent.Name())
		if m == nil {
			continue
		}
		full := filepath.Join(r.opts.Outdir, ent.Name())
		st, err := os.Stat(full)
		if err != nil || st.IsDir() || st.Size() == 0 {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		seqs[n] = struct{}{}
	}
	return seqs
}

func (r *Recorder) markSaved(t task) bool {
	p := filepath.Join(r.opts.Outdir, t.Name)
	st, err := os.Stat(p)
	if err != nil || st.Size() == 0 {
		return false
	}
	r.saved[t.Seq] = struct{}{}
	r.downloaded[t.Seq] = t.Name
	return true
}

func (r *Recorder) printFollowStatus(added []int) {
	if len(r.saved) == 0 {
		return
	}
	arr := make([]int, 0, len(r.saved))
	for n := range r.saved {
		arr = append(arr, n)
	}
	sort.Ints(arr)
	first, last := arr[0], arr[len(arr)-1]
	var missing []int
	for n := first; n <= last; n++ {
		if _, ok := r.saved[n]; !ok {
			missing = append(missing, n)
		}
	}
	status := fmt.Sprintf("[跟随] 新增 %s（%d 片）｜累计 #%d-#%d，共 %d 片｜",
		util.FormatRanges(added, 8), len(added), first, last, len(r.saved))
	if len(missing) > 0 {
		status += fmt.Sprintf("缺块 %d：%s", len(missing), util.FormatRanges(missing, 8))
	} else {
		status += "连续，无缺块"
	}
	r.log(status)
}
