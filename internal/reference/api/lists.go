package api

import (
	"context"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The page of the screening lists and the page of the country programme lists a company imported (S7-06; owner
// 2026-12-22), most recently imported first (kernel.ListCursor), audited under ref.read. A list has no owner and no name
// of its own: every holder of ref.read sees every list of the company, as by its code, and a row is the list's current
// version — always the latest imported — whose source_name says whose list it is and whose import_seq counts the
// versions imported.
const (
	CommandListScreeningLists = "screening_list.list"
	CommandListProgrammeLists = "country_programme_list.list"
)

// ListQuery asks for a page of lists. Search keeps the lists whose code or whose current version's source name contains
// the text. After is the Next of the previous page, empty for the first. Limit is 0 (kernel.DefaultListPage) to
// kernel.MaxListPage.
type ListQuery struct {
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q ListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// ListPage is a page of screening lists, each as its current version. Next is the After of the following page, empty on
// the last.
type ListPage struct {
	Lists []ListVersion
	Next  string
}

// ProgrammeListSummary is a country programme list of a page: its current version and the measures its programmes
// impose.
type ProgrammeListSummary struct {
	ProgrammeListVersion
	Measures []string `enum:"embargo,arms_embargo,sanctions,export_control"`
}

// ProgrammeListPage is a page of country programme lists. Next is the After of the following page, empty on the last.
type ProgrammeListPage struct {
	Lists []ProgrammeListSummary
	Next  string
}

// ListQueries is the pages of the lists a company imported.
type ListQueries interface {
	ListScreeningLists(ctx context.Context, q ListQuery) (ListPage, error)
	ListProgrammeLists(ctx context.Context, q ListQuery) (ProgrammeListPage, error)
}
