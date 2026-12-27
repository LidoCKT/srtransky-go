package recorder

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"srtransky/internal/m3u8"
	"srtransky/internal/util"
)

type NumberPattern struct {
	Regex   *regexp.Regexp
	Numbers []int
	Width   int
	Prefix  string
	Suffix  string
}

func escapeRe(s string) string {
	return regexp.QuoteMeta(s)
}

// DetectNumberPattern identifies the running-numbered portion of segment filenames.
func DetectNumberPattern(urls []string) *NumberPattern {
	paths := make([]string, len(urls))
	for i, u := range urls {
		paths[i] = util.Basename(u)
	}
	if len(paths) < 2 {
		return nil
	}
	type cand struct {
		length  int
		start   int
		width   int
		prefix  string
		suffix  string
		numbers []int
	}
	var candidates []cand
	numRe := regexp.MustCompile(`\d+`)
	minNeed := 3
	if len(paths) < minNeed {
		minNeed = len(paths)
	}
	for start := 0; start < len(paths); start++ {
		p := paths[start]
		idxs := numRe.FindAllStringIndex(p, -1)
		for _, loc := range idxs {
			prefix := p[:loc[0]]
			num := p[loc[0]:loc[1]]
			suffix := p[loc[1]:]
			width := len(num)
			n0, _ := strconv.Atoi(num)
			numbers := []int{n0}
			end := start + 1
			re := regexp.MustCompile(`^` + escapeRe(prefix) + `(\d{` + strconv.Itoa(width) + `,})` + escapeRe(suffix) + `$`)
			for end < len(paths) {
				mm := re.FindStringSubmatch(paths[end])
				if mm == nil {
					break
				}
				n, _ := strconv.Atoi(mm[1])
				if n != numbers[len(numbers)-1]+1 {
					break
				}
				numbers = append(numbers, n)
				end++
			}
			if len(numbers) >= minNeed {
				candidates = append(candidates, cand{
					length:  len(numbers),
					start:   start,
					width:   width,
					prefix:  prefix,
					suffix:  suffix,
					numbers: numbers,
				})
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.length > best.length || (c.length == best.length && c.start < best.start) {
			best = c
		}
	}
	re := regexp.MustCompile(`^` + escapeRe(best.prefix) + `(\d{` + strconv.Itoa(best.width) + `,})` + escapeRe(best.suffix) + `$`)
	return &NumberPattern{
		Regex:   re,
		Numbers: best.numbers,
		Width:   best.width,
		Prefix:  best.prefix,
		Suffix:  best.suffix,
	}
}

// MakeNumberedURLBuilder builds a URL for an arbitrary segment number, preserving query params.
func MakeNumberedURLBuilder(sampleURL, prefix, suffix string, width int) func(int) string {
	parsed, err := url.Parse(sampleURL)
	if err != nil {
		return func(n int) string { return sampleURL }
	}
	parts := strings.Split(parsed.Path, "/")
	dir := strings.Join(parts[:len(parts)-1], "/") + "/"
	return func(n int) string {
		u := *parsed
		u.Path = dir + prefix + fmt.Sprintf("%0*d", width, n) + suffix
		return u.String()
	}
}

func InferSequenceNumberOffset(segments []m3u8.Segment, pattern *regexp.Regexp) (int, bool) {
	if pattern == nil {
		return 0, false
	}
	var offsets []int
	for _, seg := range segments {
		m := pattern.FindStringSubmatch(util.Basename(seg.URL))
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		offsets = append(offsets, n-seg.Seq)
	}
	if len(offsets) == 0 {
		return 0, false
	}
	for _, v := range offsets[1:] {
		if v != offsets[0] {
			return 0, false
		}
	}
	return offsets[0], true
}

func RecommendedPollInterval(pl m3u8.MediaPlaylist) float64 {
	var sum float64
	var n int
	for _, s := range pl.Segments {
		if s.Dur > 0 {
			sum += s.Dur
			n++
		}
	}
	actual := pl.Target
	if n > 0 {
		actual = sum / float64(n)
	}
	iv := actual / 2
	if pl.Target/2 < iv {
		iv = pl.Target / 2
	}
	if iv < 0.5 {
		iv = 0.5
	}
	if iv > 2.0 {
		iv = 2.0
	}
	return iv
}

type FollowCandidate struct {
	Seq int
	URL string
	Key *m3u8.KeyInfo
}

func BuildFollowCandidates(segments []m3u8.Segment, lastSeenSeq *int, buildURL func(int) string, offset *int, maxGap int) (candidates []FollowCandidate, latest int, skipped []int) {
	if maxGap <= 0 {
		maxGap = 12
	}
	if len(segments) == 0 {
		if lastSeenSeq != nil {
			return nil, *lastSeenSeq, nil
		}
		return nil, 0, nil
	}
	direct := map[int]FollowCandidate{}
	latest = segments[0].Seq
	for _, seg := range segments {
		direct[seg.Seq] = FollowCandidate{Seq: seg.Seq, URL: seg.URL, Key: seg.Key}
		if seg.Seq > latest {
			latest = seg.Seq
		}
	}
	gap := 0
	if lastSeenSeq != nil {
		gap = latest - *lastSeenSeq
	}
	synthesize := gap > 0 && gap <= maxGap
	if buildURL != nil && offset != nil && lastSeenSeq != nil && synthesize {
		for seq := *lastSeenSeq + 1; seq <= latest; seq++ {
			if _, ok := direct[seq]; ok {
				continue
			}
			direct[seq] = FollowCandidate{Seq: seq, URL: buildURL(seq + *offset)}
			skipped = append(skipped, seq)
		}
	}
	for _, c := range direct {
		candidates = append(candidates, c)
	}
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if candidates[j].Seq < candidates[i].Seq {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}
	return candidates, latest, skipped
}
