package m3u8

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	attrRe   = regexp.MustCompile(`(?i)([A-Z0-9-]+)=("[^"]*"|[^,]*)`)
	masterRe = regexp.MustCompile(`(?i)#EXT-X-STREAM-INF`)
)

type Variant struct {
	Bandwidth int
	Width     int
	Height    int
	Quality   int
	URL       string
}

type KeyInfo struct {
	URI string
	IV  string
}

type Segment struct {
	Seq int
	URL string
	Dur float64
	Key *KeyInfo
}

type MediaPlaylist struct {
	Segments      []Segment
	Target        float64
	Endlist       bool
	MediaSequence int
}

func ParseAttrs(line string) map[string]string {
	attrs := map[string]string{}
	for _, m := range attrRe.FindAllStringSubmatch(line, -1) {
		key := strings.ToUpper(m[1])
		value := m[2]
		if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2 {
			value = value[1 : len(value)-1]
		}
		attrs[key] = value
	}
	return attrs
}

func IsMaster(text string) bool {
	return masterRe.MatchString(text)
}

func resolveURL(base, ref string) string {
	ref = strings.Trim(ref, `"`)
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

func ParseMaster(text, baseURL string) []Variant {
	raw := strings.Split(text, "\n")
	lines := make([]string, 0, len(raw))
	for _, l := range raw {
		l = strings.TrimSpace(strings.TrimRight(l, "\r"))
		if l != "" {
			lines = append(lines, l)
		}
	}
	var variants []Variant
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasPrefix(strings.ToUpper(line), "#EXT-X-STREAM-INF") {
			continue
		}
		attrs := ParseAttrs(line)
		bandwidth, _ := strconv.Atoi(attrs["BANDWIDTH"])
		quality, _ := strconv.Atoi(attrs["QUALITY"])
		width, height := 0, 0
		if res := attrs["RESOLUTION"]; res != "" {
			parts := strings.Split(strings.ToLower(res), "x")
			if len(parts) == 2 {
				width, _ = strconv.Atoi(parts[0])
				height, _ = strconv.Atoi(parts[1])
			}
		}
		j := i + 1
		for j < len(lines) && strings.HasPrefix(lines[j], "#") {
			j++
		}
		uri := ""
		if j < len(lines) {
			uri = strings.Trim(lines[j], `"`)
		}
		if uri != "" {
			variants = append(variants, Variant{
				Bandwidth: bandwidth,
				Width:     width,
				Height:    height,
				Quality:   quality,
				URL:       resolveURL(baseURL, uri),
			})
		}
		i = j
	}
	return variants
}

func PickHighestVariant(variants []Variant) *Variant {
	if len(variants) == 0 {
		return nil
	}
	best := variants[0]
	for _, v := range variants[1:] {
		pa := best.Width * best.Height
		pb := v.Width * v.Height
		if pb > pa || (pb == pa && v.Bandwidth > best.Bandwidth) {
			best = v
		}
	}
	return &best
}

func ParseMedia(text, baseURL string) MediaPlaylist {
	lines := strings.Split(text, "\n")
	pl := MediaPlaylist{Target: 6}
	seqSet := false
	seq := 0
	dur := 0.0
	var key *KeyInfo

	for _, raw := range lines {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			n, _ := strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
			pl.MediaSequence = n
			seq = n
			seqSet = true
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]), 64)
			if err == nil && f > 0 {
				pl.Target = f
			}
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			attrs := ParseAttrs(strings.TrimPrefix(line, "#EXT-X-KEY:"))
			method := attrs["METHOD"]
			if method == "" || method == "NONE" {
				key = nil
			} else if method == "AES-128" && attrs["URI"] != "" {
				key = &KeyInfo{URI: resolveURL(baseURL, attrs["URI"]), IV: attrs["IV"]}
			}
		case strings.HasPrefix(line, "#EXTINF:"):
			rest := strings.TrimPrefix(line, "#EXTINF:")
			part := strings.SplitN(rest, ",", 2)[0]
			f, _ := strconv.ParseFloat(strings.TrimSpace(part), 64)
			dur = f
		case strings.HasPrefix(line, "#EXT-X-ENDLIST"):
			pl.Endlist = true
		case !strings.HasPrefix(line, "#"):
			if !seqSet {
				seq = 0
				seqSet = true
			}
			var k *KeyInfo
			if key != nil {
				cp := *key
				k = &cp
			}
			pl.Segments = append(pl.Segments, Segment{
				Seq: seq,
				URL: resolveURL(baseURL, line),
				Dur: dur,
				Key: k,
			})
			seq++
		}
	}
	return pl
}

type TextFetcher func(ctx context.Context, url string) (string, error)

// ResolveMediaPlaylist follows master playlists down to the highest-quality media playlist.
func ResolveMediaPlaylist(ctx context.Context, rawURL string, fetch TextFetcher, log func(string)) (string, string, error) {
	current := rawURL
	for depth := 0; depth < 5; depth++ {
		text, err := fetch(ctx, current)
		if err != nil {
			return "", "", err
		}
		if !IsMaster(text) {
			return current, text, nil
		}
		variants := ParseMaster(text, current)
		if len(variants) == 0 {
			return "", "", fmt.Errorf("master playlist has no variants: %s", current)
		}
		best := PickHighestVariant(variants)
		if log != nil {
			log(fmt.Sprintf("master playlist: %d variant(s), selected %dx%d bandwidth=%d",
				len(variants), best.Width, best.Height, best.Bandwidth))
		}
		current = best.URL
	}
	return current, "", nil
}

func Seconds(v float64) time.Duration {
	if v <= 0 {
		return 0
	}
	return time.Duration(v * float64(time.Second))
}
