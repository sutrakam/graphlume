package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// MyBatis XML mappers. A mapper is SQL written out in full, one statement per
// <select>/<insert>/<update>/<delete> element, so each body goes through the
// same Parse the .sql path uses. Dynamic SQL elements (<if>, <where>,
// <foreach>, <include>) are dropped and the statement is then not certain;
// `#{x}` binds and `${x}` substitutions become `?`, so a table spelled as a
// substitution names nothing.

var (
	mybatisMapper    = relazy.New(`<mapper\s+namespace\s*=`)
	mybatisOpen      = relazy.New(`<(select|insert|update|delete)\b[^>]*>`)
	mybatisSelectKey = relazy.New(`(?s)<selectKey\b.*?</selectKey>`)
	mybatisTag       = relazy.New(`<[^>]+>`)
	mybatisParam     = relazy.New(`[#$]\{[^}]*\}`)
	mybatisEntities  = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&apos;", "'")
)

// MapperSQL is one statement body a MyBatis mapper declares.
type MapperSQL struct {
	// Text is the SQL with dynamic elements removed and parameters as `?`.
	Text string
	// Line is the line of the opening element.
	Line int
	// Dynamic is true when an element was removed or a `${}` substituted,
	// so the text is not exactly what runs.
	Dynamic bool
}

// IsMyBatisMapperPath reports whether a path is named like a MyBatis mapper:
// an .xml file called *Mapper.xml or *Dao.xml, or one under a mapper(s)
// directory. Name-based, so the pipeline can decide to read it unopened.
func IsMyBatisMapperPath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if !strings.HasSuffix(p, ".xml") {
		return false
	}
	base := p[strings.LastIndex(p, "/")+1:]
	return strings.HasSuffix(base, "mapper.xml") || strings.HasSuffix(base, "dao.xml") ||
		strings.Contains("/"+p, "/mapper/") || strings.Contains("/"+p, "/mappers/")
}

// MyBatisMapperSQL returns the statement bodies of a mapper document, or nil
// when the document's root is not <mapper namespace=...>.
func MyBatisMapperSQL(src string) []MapperSQL {
	if !mybatisMapper.MatchString(src) {
		return nil
	}
	var out []MapperSQL
	for _, ix := range mybatisOpen.FindAllStringSubmatchIndex(src, -1) {
		closing := "</" + src[ix[2]:ix[3]] + ">"
		end := strings.Index(src[ix[1]:], closing)
		if end < 0 {
			continue
		}
		body := src[ix[1] : ix[1]+end]
		body = strings.NewReplacer("<![CDATA[", " ", "]]>", " ").Replace(body)
		body = mybatisSelectKey.ReplaceAllString(body, " ")
		dynamic := mybatisTag.MatchString(body) || strings.Contains(body, "${")
		body = mybatisTag.ReplaceAllString(body, " ")
		body = mybatisParam.ReplaceAllString(body, "?")
		body = strings.Join(strings.Fields(mybatisEntities.Replace(body)), " ")
		if body == "" {
			continue
		}
		out = append(out, MapperSQL{Text: body, Line: 1 + strings.Count(src[:ix[0]], "\n"), Dynamic: dynamic})
	}
	return out
}
