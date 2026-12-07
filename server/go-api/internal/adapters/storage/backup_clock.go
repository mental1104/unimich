package storage

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 日期语法和有效偏移沿用冻结ExifDateTime/TimeParsing规则；这里只返回当地日历，不换算为UTC。
var backupNumericClock = regexp.MustCompile(`^(\d{1,6})([:\-])(\d{1,2})([:\-])(\d{1,2})([ T])(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?$`)
var backupClockOffset = regexp.MustCompile(`(?:UTC)?([+−-])(\d{1,2})(?::?(\d{2})(?::(\d{2}))?)?$`)
var backupClockAbbreviation = regexp.MustCompile(`(?i)\s([a-z]{2,5})$`)
var backupLooseTime = regexp.MustCompile(`(?:^| )(\d{1,2}):(\d{2}):(\d{2})(?: ([aApP][mM]))?(?: |$)`)
var backupClockOffsets = map[int]bool{-660: true, -600: true, -570: true, -540: true, -510: true, -480: true, -420: true, -360: true, -300: true, -240: true, -210: true, -180: true, -150: true, -120: true, -60: true, 0: true, 60: true, 120: true, 180: true, 210: true, 240: true, 270: true, 300: true, 330: true, 345: true, 360: true, 390: true, 420: true, 480: true, 510: true, 525: true, 540: true, 570: true, 585: true, 600: true, 630: true, 660: true, 720: true, 765: true, 780: true, 825: true, 840: true}

const backupClockAbbreviations = " UTC GMT NST NDT ADT EST EDT CDT MST MDT PST PDT AKST AKDT HST WET WEST CET CEST EET EEST MSK TRT WAT CAT SAST EAT IRST IRDT AFT PKT NPT MMT ICT SGT HKT PHT JST KST AWST ACST ACDT AEST AEDT NZST NZDT CHAST CHADT COT PET VET BOT CLT CLST ART BRT UYT CVT AZOT MUT SCT "

// backupClockLocalPart 按冻结规则从value取出偏移后的当地日期；无有效时区时保留原文供日期校验失败回退。
func backupClockLocalPart(value string) string {
	text := strings.TrimSpace(value)
	working := text
	var abbreviation string
	if !strings.HasSuffix(text, " UTC") && !strings.HasSuffix(text, " Z") {
		if match := backupClockAbbreviation.FindStringSubmatchIndex(text); match != nil {
			abbreviation = strings.ToUpper(text[match[2]:match[3]])
			working = text[:match[0]]
		}
	}
	// 原extractZone的Z分支匹配第一个Z；数值偏移必须属于冻结的实际时区集合。
	if index := strings.IndexByte(working, 'Z'); index >= 0 {
		return working[:index]
	}
	if match := backupClockOffset.FindStringSubmatchIndex(working); match != nil {
		hour, _ := strconv.Atoi(working[match[4]:match[5]])
		minute, second := 0, 0
		if match[6] >= 0 {
			minute, _ = strconv.Atoi(working[match[6]:match[7]])
		}
		if match[8] >= 0 {
			second, _ = strconv.Atoi(working[match[8]:match[9]])
		}
		offset := hour*60 + minute
		if working[match[2]:match[3]] != "+" {
			offset = -offset
		}
		if second == 0 && backupClockOffsets[offset] {
			return working[:match[0]]
		}
	}
	if abbreviation != "" && strings.Contains(backupClockAbbreviations, " "+abbreviation+" ") {
		return working
	}
	return text
}

// backupParsedClock 以value的当地日历生成归档名；支持原格式和24点进位，非法日期/偏移返回false使用DTO回退。
func backupParsedClock(value string) (time.Time, bool) {
	text := backupClockLocalPart(value)
	if match := backupNumericClock.FindStringSubmatch(text); match != nil {
		if match[2] != match[4] || match[2] == ":" && match[6] != " " || match[6] == "T" && (len(match[3]) != 2 || len(match[5]) != 2) {
			return time.Time{}, false
		}
		var parts [6]int
		for i, index := range []int{1, 3, 5, 7, 8, 9} {
			if match[index] != "" {
				parts[i], _ = strconv.Atoi(match[index])
			}
		}
		if parts[0] < 2 || parts[3] > 24 || parts[4] > 59 || parts[5] > 59 {
			return time.Time{}, false
		}
		if parts[3] == 24 && (parts[4] != 0 || parts[5] != 0 || strings.Trim(match[10], "0") != "") {
			return time.Time{}, false
		}
		date := time.Date(parts[0], time.Month(parts[1]), parts[2], 0, 0, 0, 0, time.UTC)
		if date.Year() != parts[0] || int(date.Month()) != parts[1] || date.Day() != parts[2] {
			return time.Time{}, false
		}
		return date.Add(time.Duration(parts[3])*time.Hour + time.Duration(parts[4])*time.Minute + time.Duration(parts[5])*time.Second), true
	}
	// 原宽松格式只允许英文月份和固定时间位数，AM/PM大小写由冻结样例单独验证。
	loose := backupLooseTime.FindStringSubmatch(text)
	if loose == nil || loose[4] == "" && len(loose[1]) != 2 {
		return time.Time{}, false
	}
	if loose[4] != "" {
		hour, _ := strconv.Atoi(loose[1])
		if hour < 1 || hour > 12 {
			return time.Time{}, false
		}
		text = strings.TrimSuffix(text, loose[4]) + strings.ToUpper(loose[4])
	}
	for _, layout := range []string{"Jan 2 2006 15:04:05", "Jan 2 2006, 15:04:05", "Mon Jan 2 15:04:05 2006", "Mon 2 Jan 2006 3:04:05 PM", "Mon 2 Jan 2006 15:04:05", "2 Jan 2006 3:04:05 PM", "2 Jan 2006 15:04:05"} {
		parsed, err := time.Parse(layout, text)
		if err != nil || parsed.Year() < 2 {
			continue
		}
		// Go忽略星期名与日期的矛盾，原Luxon拒绝，必须补做同样校验。
		if strings.HasPrefix(layout, "Mon ") && !strings.EqualFold(text[:3], parsed.Weekday().String()[:3]) {
			continue
		}
		return parsed, true
	}
	return time.Time{}, false
}
