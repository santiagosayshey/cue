package credits

import (
	"slices"
	"strings"
	"unicode"
)

type nonPerformingTag struct {
	key  string
	role Role
}

// ParseFileTagCredits conservatively maps raw audio file tags into ordered track credits:
//   - prefers multi-value ARTISTS over ARTIST and ALBUMARTISTS over ALBUMARTIST
//   - detects compilations (COMPILATION=1/true or Various Artists/VA/Soundtrack album artist)
//     and emits guest credits without ever creating a "Various Artists" entry
//   - splits ONLY explicit feat./ft./featuring markers (never &, and, commas, or slashes)
//   - assigns primary/featured/guest roles according to ALBUMARTIST overlap
//   - maps non-performing tags directly and stacks them freely alongside performing roles
func ParseFileTagCredits(tags map[string][]string) []RawCredit {
	if len(tags) == 0 {
		return nil
	}

	upper := normalizeTagMap(tags)
	rawTrackArtists := firstNonEmptyTagSlice(upper, "ARTISTS", "ARTIST")
	rawAlbumArtists := firstNonEmptyTagSlice(upper, "ALBUMARTISTS", "ALBUMARTIST", "ALBUM ARTIST")
	compilation := isCompilation(upper, rawAlbumArtists)

	mainNames, explicitFeatured := splitAllArtistTags(rawTrackArtists)
	performing := buildPerformingCredits(mainNames, explicitFeatured, rawAlbumArtists, compilation)
	nonPerforming := buildNonPerformingCredits(upper)

	return finalizeRawCredits(performing, nonPerforming)
}

func normalizeTagMap(tags map[string][]string) map[string][]string {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	upper := make(map[string][]string, len(tags))
	for _, k := range keys {
		uk := strings.ToUpper(strings.TrimSpace(k))
		if uk == "" {
			continue
		}
		for _, v := range tags[k] {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				upper[uk] = append(upper[uk], trimmed)
			}
		}
	}
	return upper
}

func firstNonEmptyTagSlice(upper map[string][]string, keys ...string) []string {
	for _, k := range keys {
		if vals := upper[k]; len(vals) > 0 {
			return vals
		}
	}
	return nil
}

func isCompilation(upper map[string][]string, albumArtists []string) bool {
	for _, key := range []string{"COMPILATION", "TCMP"} {
		for _, v := range upper[key] {
			lv := strings.ToLower(strings.TrimSpace(v))
			if lv == "1" || lv == "true" {
				return true
			}
		}
	}
	for _, aa := range albumArtists {
		switch NormalizeArtistName(aa) {
		case "various artists", "va", "soundtrack":
			return true
		}
	}
	return false
}

func isPlaceholderVariousArtists(name string) bool {
	return NormalizeArtistName(name) == "various artists"
}

func splitAllArtistTags(rawArtists []string) ([]string, []string) {
	var mainNames []string
	var featuredNames []string
	for _, raw := range rawArtists {
		mainPart, featParts := splitArtistFeatures(raw)
		if mainPart != "" && !isPlaceholderVariousArtists(mainPart) {
			mainNames = append(mainNames, mainPart)
		}
		for _, fp := range featParts {
			if fp != "" && !isPlaceholderVariousArtists(fp) {
				featuredNames = append(featuredNames, fp)
			}
		}
	}
	return mainNames, featuredNames
}

// splitArtistFeatures splits explicit feat./ft./featuring markers (including parenthesized
// or bracketed forms) without ever splitting &, and, commas, or slashes.
func splitArtistFeatures(raw string) (string, []string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}

	var featured []string
	var mainBuilder strings.Builder
	strippedInline := false
	i := 0
	for i < len(s) {
		if s[i] == '(' || s[i] == '[' {
			if feat, nextIdx, ok := extractBracketedFeature(s, i); ok {
				featured = append(featured, feat...)
				i = nextIdx
				continue
			}
		}
		if i > 0 && isSpaceByte(s[i-1]) {
			if feat, ok := extractInlineFeature(s[i:]); ok {
				featured = append(featured, feat...)
				strippedInline = true
				break
			}
		}
		mainBuilder.WriteByte(s[i])
		i++
	}

	main := cleanArtistFragment(mainBuilder.String())
	if strippedInline {
		main = strings.TrimRightFunc(main, func(r rune) bool {
			return r == ',' || r == ';' || unicode.IsSpace(r)
		})
	}
	return main, featured
}

func extractInlineFeature(tail string) ([]string, bool) {
	markerLen := matchFeatureKeyword(tail)
	if markerLen == 0 {
		return nil, false
	}
	rest := strings.TrimSpace(tail[markerLen:])
	if rest == "" {
		return nil, true
	}
	var featured []string
	subMain, subFeat := splitArtistFeatures(rest)
	if subMain != "" {
		featured = append(featured, subMain)
	}
	featured = append(featured, subFeat...)
	return featured, true
}

func extractBracketedFeature(s string, openIdx int) ([]string, int, bool) {
	closeCh := byte(')')
	if s[openIdx] == '[' {
		closeCh = ']'
	}
	innerStart := openIdx + 1
	for innerStart < len(s) && isSpaceByte(s[innerStart]) {
		innerStart++
	}
	markerLen := matchFeatureKeyword(s[innerStart:])
	if markerLen == 0 {
		return nil, openIdx, false
	}

	closeIdx := strings.IndexByte(s[innerStart+markerLen:], closeCh)
	var content string
	var nextIdx int
	if closeIdx < 0 {
		content = strings.TrimSpace(s[innerStart+markerLen:])
		nextIdx = len(s)
	} else {
		endPos := innerStart + markerLen + closeIdx
		content = strings.TrimSpace(s[innerStart+markerLen : endPos])
		nextIdx = endPos + 1
	}

	var feats []string
	if content != "" {
		subMain, subFeat := splitArtistFeatures(content)
		if subMain != "" {
			feats = append(feats, subMain)
		}
		feats = append(feats, subFeat...)
	}
	return feats, nextIdx, true
}

// matchFeatureKeyword checks whether s starts with feat., feat, ft., ft, or featuring
// followed immediately by at least one whitespace character. Returns bytes consumed (including
// trailing whitespace) or 0 if no match.
func matchFeatureKeyword(s string) int {
	keywords := []string{"featuring", "feat.", "feat", "ft.", "ft"}
	for _, kw := range keywords {
		if len(s) <= len(kw) {
			continue
		}
		if !strings.EqualFold(s[:len(kw)], kw) {
			continue
		}
		if !isSpaceByte(s[len(kw)]) {
			continue
		}
		end := len(kw)
		for end < len(s) && isSpaceByte(s[end]) {
			end++
		}
		return end
	}
	return 0
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func cleanArtistFragment(s string) string {
	return strings.TrimFunc(s, unicode.IsSpace)
}

func buildPerformingCredits(
	mainNames []string,
	explicitFeatured []string,
	rawAlbumArtists []string,
	compilation bool,
) []RawCredit {
	if compilation {
		return assemblePerforming(mainNames, explicitFeatured, RoleGuest)
	}

	albumArtistSet := make(map[string]struct{}, len(rawAlbumArtists))
	for _, aa := range rawAlbumArtists {
		if norm := NormalizeArtistName(aa); norm != "" {
			albumArtistSet[norm] = struct{}{}
		}
	}

	if len(albumArtistSet) == 0 {
		return assemblePerforming(mainNames, explicitFeatured, RolePrimary)
	}

	var matched []string
	var unmatched []string
	for _, name := range mainNames {
		if _, ok := albumArtistSet[NormalizeArtistName(name)]; ok {
			matched = append(matched, name)
		} else {
			unmatched = append(unmatched, name)
		}
	}

	// Zero overlap between track artists and ALBUMARTIST (for example Solo (Reprise) on Blonde):
	// track performers are guest artists so they do not pollute album primary ownership.
	if len(matched) == 0 {
		return assemblePerforming(mainNames, explicitFeatured, RoleGuest)
	}

	featured := make([]string, 0, len(unmatched)+len(explicitFeatured))
	featured = append(featured, unmatched...)
	featured = append(featured, explicitFeatured...)
	return assemblePerforming(matched, featured, RolePrimary)
}

func assemblePerforming(leadNames []string, featuredNames []string, leadRole Role) []RawCredit {
	out := make([]RawCredit, 0, len(leadNames)+len(featuredNames))
	for _, name := range leadNames {
		out = append(out, RawCredit{ArtistName: name, Role: leadRole})
	}
	for _, name := range featuredNames {
		out = append(out, RawCredit{ArtistName: name, Role: RoleFeatured})
	}
	return out
}

func buildNonPerformingCredits(upper map[string][]string) []RawCredit {
	nonPerformingTags := []nonPerformingTag{
		{key: "PRODUCER", role: RoleProducer},
		{key: "ENGINEER", role: RoleEngineer},
		{key: "MIXER", role: RoleMixer},
		{key: "COMPOSER", role: RoleComposer},
		{key: "LYRICIST", role: RoleLyricist},
		{key: "CONDUCTOR", role: RoleConductor},
		{key: "REMIXER", role: RoleRemixer},
	}

	var out []RawCredit
	for _, mapping := range nonPerformingTags {
		for _, raw := range upper[mapping.key] {
			name := strings.TrimSpace(raw)
			if name == "" || isPlaceholderVariousArtists(name) {
				continue
			}
			out = append(out, RawCredit{ArtistName: name, Role: mapping.role})
		}
	}
	return out
}

func finalizeRawCredits(performing []RawCredit, nonPerforming []RawCredit) []RawCredit {
	type normPair struct {
		name string
		role Role
	}

	seenPerforming := make(map[string]struct{}, len(performing))
	seenPair := make(map[normPair]struct{}, len(performing)+len(nonPerforming))
	out := make([]RawCredit, 0, len(performing)+len(nonPerforming))

	for _, c := range performing {
		norm := NormalizeArtistName(c.ArtistName)
		if norm == "" {
			continue
		}
		if _, exists := seenPerforming[norm]; exists {
			continue
		}
		seenPerforming[norm] = struct{}{}
		seenPair[normPair{name: norm, role: c.Role}] = struct{}{}
		out = append(out, RawCredit{
			ArtistName: c.ArtistName,
			Role:       c.Role,
			Position:   len(out),
		})
	}

	for _, c := range nonPerforming {
		norm := NormalizeArtistName(c.ArtistName)
		if norm == "" {
			continue
		}
		key := normPair{name: norm, role: c.Role}
		if _, dup := seenPair[key]; dup {
			continue
		}
		seenPair[key] = struct{}{}
		out = append(out, RawCredit{
			ArtistName: c.ArtistName,
			Role:       c.Role,
			Position:   len(out),
		})
	}

	if len(out) == 0 {
		return nil
	}
	return out
}
