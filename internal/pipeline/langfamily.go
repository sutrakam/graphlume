package pipeline

import "github.com/satyendrakumarsingh/graphlume/internal/indexer"

// LanguageFamily is the file languages the compiler indexer for lang reads
// (an indexer.Language value, as enrich.Step.Language records it), for
// measuring coverage against what the indexers could prove.
func LanguageFamily(lang string) map[string]bool { return languageFamily(indexer.Language(lang)) }
