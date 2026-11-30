package search

import "testing"

func TestFuseRRFRerankTextIsTheVectorBestChunk(t *testing.T) {
	a := sourceKey{sourceType: "record", sourceID: 1}
	b := sourceKey{sourceType: "record", sourceID: 2}
	fts := []chunkHit{
		{chunkID: 10, sourceType: a.sourceType, sourceID: a.sourceID, chunkText: "fts chunk of a", searchText: "fts search a", sectionPath: "x"},
		{chunkID: 20, sourceType: b.sourceType, sourceID: b.sourceID, chunkText: "fts chunk of b", searchText: "fts search b", sectionPath: "y"},
	}
	vec := []chunkHit{
		{chunkID: 11, sourceType: a.sourceType, sourceID: a.sourceID, chunkText: "vec chunk of a", searchText: "vec search a", sectionPath: "z"},
	}
	got := fuseRRF(fts, vec, 10)
	byKey := map[sourceKey]fusedCandidate{}
	for _, c := range got {
		byKey[c.key] = c
	}
	if c := byKey[a]; c.searchText != "vec search a" || c.chunkText != "vec chunk of a" || c.sectionPath != "z" {
		t.Fatalf("item with a vector hit must use the vector chunk, got %+v", c)
	}
	if c := byKey[b]; c.searchText != "fts search b" || c.chunkText != "fts chunk of b" {
		t.Fatalf("item without a vector hit keeps the keyword chunk, got %+v", c)
	}

	onlyVec := fuseRRF(nil, vec, 10)
	if len(onlyVec) != 1 || onlyVec[0].searchText != "vec search a" {
		t.Fatalf("vector-only item: %+v", onlyVec)
	}
}

func TestFuseRRFKeepsRankingByFusedScore(t *testing.T) {
	a := chunkHit{chunkID: 1, sourceType: "record", sourceID: 1, searchText: "a"}
	b := chunkHit{chunkID: 2, sourceType: "record", sourceID: 2, searchText: "b"}
	got := fuseRRF([]chunkHit{a, b}, []chunkHit{b}, 10)
	if len(got) != 2 || got[0].key.sourceID != 2 {
		t.Fatalf("item found by both channels must rank first: %+v", got)
	}
}
