package config

import "testing"

func TestAdmissionLookaheadDefaultsToOne(t *testing.T) {
	p := PipelineConfig{}
	applyPipelineDefaults(&p)
	if p.AdmissionLookahead != 1 {
		t.Fatalf("admission_lookahead default = %d, want 1", p.AdmissionLookahead)
	}
}

func TestAdmissionLookaheadMustBePositive(t *testing.T) {
	p := PipelineConfig{}
	applyPipelineDefaults(&p)
	p.AdmissionLookahead = -1
	if err := p.validate(); err == nil {
		t.Fatal("negative admission_lookahead was accepted")
	}
}
