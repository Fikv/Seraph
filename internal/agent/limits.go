package agent

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var limitRe = regexp.MustCompile(`(?i)(hit your (\S+ )*(limit|quota)|usage limit|limit reached|limit exceeded|out of (usage )?credits|out of (fast |premium )?requests|insufficient (credits|quota)|spend limit|quota exceeded|resource_exhausted|rate_limit_error|too many requests|\b429\b|usage cap|exceeded your (current )?quota|upgrade (your plan|to pro) to continue)`)

func IsLimitText(s string) bool {
	return s != "" && limitRe.MatchString(s)
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

var (
	resetClockRe = regexp.MustCompile(`(?i)resets?\s+(?:at\s+)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)?(?:\s*\(([^)]+)\))?`)
	retryInRe    = regexp.MustCompile(`(?i)(?:try again|retry|resets?)\s+in\s+(\d+)\s*(second|sec|s|minute|min|m|hour|hr|h)`)
)

func ResetFromText(s string, now time.Time) time.Time {
	if m := retryInRe.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := time.Minute
		switch strings.ToLower(m[2])[0] {
		case 's':
			unit = time.Second
		case 'h':
			unit = time.Hour
		}
		return now.Add(time.Duration(n) * unit)
	}
	m := resetClockRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	switch strings.ToLower(m[3]) {
	case "pm":
		if h < 12 {
			h += 12
		}
	case "am":
		if h == 12 {
			h = 0
		}
	}
	if h > 23 || min > 59 {
		return time.Time{}
	}
	loc := now.Location()
	if m[4] != "" {
		if l, err := time.LoadLocation(strings.TrimSpace(m[4])); err == nil {
			loc = l
		}
	}
	n := now.In(loc)
	t := time.Date(n.Year(), n.Month(), n.Day(), h, min, 0, 0, loc)
	if !t.After(n) {
		t = t.Add(24 * time.Hour)
	}
	return t
}
