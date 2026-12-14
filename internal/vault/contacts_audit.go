package vault

import (
	"context"
	"slices"
)

// Collision is a display name that more than one username in a source
// resolves to.
type Collision struct {
	SourceID int64     `json:"source_id"`
	Name     string    `json:"name"`
	Members  []Contact `json:"members"` // most active first
}

// Audit is what needs the user's attention among the contacts.
type Audit struct {
	// Unaliased: visible direct and group chats without an alias, most
	// messages first.
	Unaliased []Contact `json:"unaliased"`
	// Drifted: contacts whose upstream name moved on since they were last
	// reviewed (or aliased), most active first.
	Drifted []Contact `json:"drifted"`
	// Speakers: visible group-only speakers without an alias, most group
	// messages first.
	Speakers []Contact `json:"speakers"`
	// Collisions: names shared by several usernames, most active first.
	Collisions []Collision `json:"collisions"`
	// Totals before Top cut the sections.
	UnaliasedTotal  int `json:"unaliased_total"`
	DriftedTotal    int `json:"drifted_total"`
	SpeakersTotal   int `json:"speakers_total"`
	CollisionsTotal int `json:"collisions_total"`
}

// AuditOptions tunes ContactAudit.
type AuditOptions struct {
	Top int // at most this many entries per section; 0 = all
	// IncludeGroupMembers makes every group-only speaker count for
	// collisions; without it only chats and aliased members do. Drift and
	// Speakers always cover group-only speakers.
	IncludeGroupMembers bool
	// Sources keeps these sources (accounts); empty keeps all.
	Sources []int64
}

// ContactAudit finds unaliased active chats, upstream name drift, display
// name collisions and unaliased group speakers.
func (v *Vault) ContactAudit(ctx context.Context, o AuditOptions) (*Audit, error) {
	all, err := v.ContactList(ctx, ContactQuery{IncludeGroupMembers: true})
	if err != nil {
		return nil, err
	}
	a := &Audit{Unaliased: []Contact{}, Drifted: []Contact{}, Speakers: []Contact{}, Collisions: []Collision{}}
	byName := map[PrefID][]Contact{}
	var order []PrefID
	for _, c := range all {
		if len(o.Sources) > 0 && !slices.Contains(o.Sources, c.SourceID) {
			continue
		}
		switch {
		case !c.GroupOnly && !c.Hidden && c.Alias == "" && (c.Kind == "direct" || c.Kind == "group"):
			a.Unaliased = append(a.Unaliased, c)
		case c.GroupOnly && !c.Hidden && c.Alias == "" && c.GroupMessages > 0:
			a.Speakers = append(a.Speakers, c)
		}
		if c.Drifted {
			a.Drifted = append(a.Drifted, c)
		}
		if c.GroupOnly && c.Alias == "" && !o.IncludeGroupMembers {
			continue
		}
		k := PrefID{c.SourceID, nameKey(c.Name)}
		if _, ok := byName[k]; !ok {
			order = append(order, k)
		}
		byName[k] = append(byName[k], c)
	}
	slices.SortStableFunc(a.Unaliased, func(x, y Contact) int { return y.DirectMessages - x.DirectMessages })
	slices.SortStableFunc(a.Speakers, func(x, y Contact) int { return y.GroupMessages - x.GroupMessages })
	for _, k := range order {
		ms := byName[k]
		if len(ms) < 2 {
			continue
		}
		for i := range ms {
			ms[i].Collides = true
		}
		a.Collisions = append(a.Collisions, Collision{SourceID: k.SourceID, Name: ms[0].Name, Members: ms})
	}
	a.UnaliasedTotal, a.DriftedTotal = len(a.Unaliased), len(a.Drifted)
	a.SpeakersTotal, a.CollisionsTotal = len(a.Speakers), len(a.Collisions)
	if o.Top > 0 {
		a.Unaliased = a.Unaliased[:min(o.Top, len(a.Unaliased))]
		a.Drifted = a.Drifted[:min(o.Top, len(a.Drifted))]
		a.Speakers = a.Speakers[:min(o.Top, len(a.Speakers))]
		a.Collisions = a.Collisions[:min(o.Top, len(a.Collisions))]
	}
	return a, nil
}
