// Package exactedge plants edges marked exact.
package exactedge

import "github.com/satyendrakumarsingh/graphlume/pkg/model"

const proven = model.ConfidenceExact

func planted(src, dst int64, edges []model.Edge) model.Edge {
	e := model.Edge{SrcID: src, DstID: dst, Confidence: model.ConfidenceExact} // want
	e.Confidence = proven                                                      // want
	edges[0].Confidence = model.ConfidenceExact                                // want
	p := &edges[1]
	p.Confidence = model.ConfidenceExact // want
	return e
}

func trust(typed bool) (model.Confidence, model.SourceType) {
	if !typed {
		return model.ConfidenceHigh, model.SourceInferred
	}
	return model.ConfidenceExact, model.SourceCompiler // want
}

func gradeAll() func() (model.Confidence, model.SourceType) {
	return func() (model.Confidence, model.SourceType) {
		return model.ConfidenceExact, model.SourceCompiler // want
	}
}

type site struct{ Confidence model.Confidence }

func clean(src, dst int64, c model.Confidence, edges []model.Edge) []model.Edge {
	edges = append(edges, model.Edge{SrcID: src, DstID: dst, Confidence: model.ConfidenceHigh})
	edges = append(edges, model.Edge{SrcID: src, DstID: dst, Confidence: c})
	edges[0].Confidence = c
	s := site{Confidence: model.ConfidenceExact}
	s.Confidence = model.ConfidenceExact
	_ = s
	if edges[0].Confidence == model.ConfidenceExact {
		edges[0].Confidence = model.ConfidenceHigh
	}
	return edges
}

func floor() model.Confidence { return model.ConfidenceExact }
