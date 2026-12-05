package mail

import "strings"

// protocolFlagKeywords maps one public flag to the IMAP keyword it sets. The
// three system flags keep their backslash form; the other three are keywords
// that iCloud lists in PERMANENTFLAGS.
var protocolFlagKeywords = map[MessageFlag]string{
	FlagSeen:      "\\Seen",
	FlagFlagged:   "\\Flagged",
	FlagAnswered:  "\\Answered",
	FlagForwarded: "$Forwarded",
	FlagJunk:      "$Junk",
	FlagNotJunk:   "$NotJunk",
}

// protocolDelta builds the exact keyword delta of one flag request. A color add
// also sets Flagged, because Apple Mail ignores the color keywords on a message
// without it. A color remove clears all three color keywords and leaves Flagged
// alone.
func protocolDelta(input SetFlagsInput) []string {
	var out []string
	seen := make(map[string]struct{}, MaxFlagsPerStore)
	appendKeyword := func(keyword string) {
		if keyword == "" {
			return
		}
		if _, duplicate := seen[strings.ToLower(keyword)]; duplicate {
			return
		}
		seen[strings.ToLower(keyword)] = struct{}{}
		out = append(out, keyword)
	}
	for _, flag := range input.Flags {
		appendKeyword(protocolFlagKeywords[flag])
	}
	if input.Color != "" {
		if input.Operation == FlagOperationRemove {
			for _, keyword := range colorKeywords {
				appendKeyword(keyword)
			}
		} else {
			appendKeyword(protocolFlagKeywords[FlagFlagged])
			if keywords, ok := ColorKeywords(input.Color); ok {
				for _, keyword := range keywords {
					appendKeyword(keyword)
				}
			}
		}
	}
	if len(out) > MaxFlagsPerStore {
		return out[:MaxFlagsPerStore]
	}
	return out
}

// colorFromFlags returns the stored color of one message. A message without
// Flagged has no color, and an unknown bit pattern reports none instead of a
// guess.
func colorFromFlags(flags []string) *MessageColor {
	flagged := false
	bits := make(map[string]bool, 3)
	for _, flag := range flags {
		switch strings.ToLower(flag) {
		case "\\flagged":
			flagged = true
		case "$mailflagbit0":
			bits["$MailFlagBit0"] = true
		case "$mailflagbit1":
			bits["$MailFlagBit1"] = true
		case "$mailflagbit2":
			bits["$MailFlagBit2"] = true
		}
	}
	if !flagged {
		return nil
	}
	for _, candidate := range []MessageColor{ColorRed, ColorOrange, ColorYellow, ColorGreen, ColorBlue, ColorPurple, ColorGray} {
		keywords, _ := ColorKeywords(candidate)
		if len(keywords) != len(bits) {
			continue
		}
		matches := true
		for _, keyword := range keywords {
			if !bits[keyword] {
				matches = false
				break
			}
		}
		if matches {
			color := candidate
			return &color
		}
	}
	return nil
}
