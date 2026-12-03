package app_test

import (
	"testing"

	"github.com/rbretschneider/ownership_board/internal/app"
	"github.com/rbretschneider/ownership_board/internal/domain"
)

// 2026-12-03: one repo's autonomous stories filled the board-wide in-flight cap,
// so two other repos' stories sat in Ready for days. The limit is now per repo.
func TestTheInFlightLimitIsPerRepo(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	web := f.repo("acme/web")
	first := f.mustCreateAutonomous(api.ID)
	f.mustCreateAutonomous(api.ID)
	webStory := f.mustCreateAutonomous(web.ID)

	if work := f.mustClaim(agent, app.ClaimInput{}); work.Ticket.Ticket.ID != first {
		t.Fatalf("claimed #%d, want #%d", work.Ticket.Ticket.ID, first)
	}
	if work := f.mustClaim(other, app.ClaimInput{}); work.Ticket.Ticket.ID != webStory {
		t.Fatalf("claimed #%d, want the other repo's story #%d while acme/api is at its limit", work.Ticket.Ticket.ID, webStory)
	}
	third := domain.Actor{Kind: domain.ActorAgent, ID: 9, Name: "loop-c"}
	f.requireNoClaim(third, "a second acme/api story while acme/api is at its limit of 1")
}

// Claims share the workers across repos: of the claimable tickets, the one whose
// repo has the fewest tickets held by a worker goes first, whatever the rank.
func TestAClaimPrefersTheRepoWithTheFewestHeldTickets(t *testing.T) {
	f := newFixture(t)
	api := f.repo("acme/api")
	web := f.repo("acme/web")
	held := f.ticket("api one", api.ID)
	f.toReady(held)
	apiNext := f.ticket("api two", api.ID)
	f.toReady(apiNext)
	webNext := f.ticket("web one", web.ID)
	f.toReady(webNext)

	if work := f.mustClaim(agent, app.ClaimInput{}); work.Ticket.Ticket.ID != held {
		t.Fatalf("claimed #%d, want the top-ranked #%d", work.Ticket.Ticket.ID, held)
	}
	if work := f.mustClaim(other, app.ClaimInput{}); work.Ticket.Ticket.ID != webNext {
		t.Fatalf("claimed #%d, want acme/web's #%d: acme/api already has a ticket held", work.Ticket.Ticket.ID, webNext)
	}
}
