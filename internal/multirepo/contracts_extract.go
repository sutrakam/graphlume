package multirepo

import (
	"path/filepath"
	"regexp"
	"strings"
)

// ExtractedContract represents a canonical service contract URI parsed from
// a .proto, OpenAPI, or broker topic declaration.
type ExtractedContract struct {
	URI        string `json:"contract_uri"` // e.g. "grpc://billing.v1.ChargeService/Create"
	Role       string `json:"role"`         // "producer" | "consumer"
	FilePath   string `json:"file_path"`
	Line       int    `json:"line"`
	Confidence string `json:"confidence"` // "exact" | "inferred"
}

var (
	protoPkgRe = regexp.MustCompile(`^\s*package\s+([A-Za-z0-9_.]+)\s*;`)
	protoSvcRe = regexp.MustCompile(`^\s*service\s+([A-Za-z0-9_]+)\s*\{`)
	protoRPCRe = regexp.MustCompile(`^\s*rpc\s+([A-Za-z0-9_]+)\s*\(`)
	openAPIRe  = regexp.MustCompile(`^\s*(/[^:\s]+)\s*:\s*$`)
	kafkaPubRe = regexp.MustCompile(`(?i)\b(?:publish|produce|emit)\w*\([^)]*["']([a-zA-Z0-9._-]{3,})["']`)
	kafkaSubRe = regexp.MustCompile(`(?i)\b(?:consume|subscribe)\w*\([^)]*["']([a-zA-Z0-9._-]{3,})["']`)
)

// ExtractContractsFromContent parses canonical contract URIs from a single file.
func ExtractContractsFromContent(filePath, content string) []ExtractedContract {
	norm := filepath.ToSlash(filePath)
	ext := strings.ToLower(filepath.Ext(norm))
	var out []ExtractedContract

	lines := strings.Split(content, "\n")
	if ext == ".proto" {
		var pkg, svc string
		for idx, ln := range lines {
			if m := protoPkgRe.FindStringSubmatch(ln); len(m) == 2 {
				pkg = m[1]
			} else if m := protoSvcRe.FindStringSubmatch(ln); len(m) == 2 {
				svc = m[1]
			} else if m := protoRPCRe.FindStringSubmatch(ln); len(m) == 2 && svc != "" {
				fq := svc
				if pkg != "" {
					fq = pkg + "." + svc
				}
				out = append(out, ExtractedContract{
					URI:        "grpc://" + fq + "/" + m[1],
					Role:       "producer",
					FilePath:   norm,
					Line:       idx + 1,
					Confidence: "exact",
				})
			}
		}
		return out
	}

	if strings.Contains(strings.ToLower(norm), "openapi") && (ext == ".yaml" || ext == ".yml") {
		inPaths := false
		for idx, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if trimmed == "paths:" {
				inPaths = true
				continue
			}
			if inPaths && len(ln) > 0 && ln[0] != ' ' && ln[0] != '\t' && !strings.HasPrefix(trimmed, "#") {
				inPaths = false
			}
			if inPaths {
				if m := openAPIRe.FindStringSubmatch(ln); len(m) == 2 {
					out = append(out, ExtractedContract{
						URI:        "http://" + m[1],
						Role:       "producer",
						FilePath:   norm,
						Line:       idx + 1,
						Confidence: "exact",
					})
				}
			}
		}
		return out
	}

	for idx, ln := range lines {
		if m := kafkaPubRe.FindStringSubmatch(ln); len(m) == 2 {
			out = append(out, ExtractedContract{
				URI:        "kafka://" + m[1],
				Role:       "producer",
				FilePath:   norm,
				Line:       idx + 1,
				Confidence: "inferred",
			})
		}
		if m := kafkaSubRe.FindStringSubmatch(ln); len(m) == 2 {
			out = append(out, ExtractedContract{
				URI:        "kafka://" + m[1],
				Role:       "consumer",
				FilePath:   norm,
				Line:       idx + 1,
				Confidence: "inferred",
			})
		}
	}
	return out
}
