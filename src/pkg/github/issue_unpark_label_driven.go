package github

import (
	"context"
	"fmt"
	"slices"
	"strings"

	gh "github.com/google/go-github/v72/github"

	"github.com/hivecommons/hive/pkg/stageengine"
	"github.com/hivecommons/hive/pkg/stagelabels"
)

// This file is the label-driven accepted-command path of the issue un-park
// sweep: what tryUnparkIssue does with a `/hive approve` or `/hive decision`
// it accepts on a label-driven repo with label approval configured (R5) —
// which park labels come off (only the hive's own, plus the lifecycle bot's
// that a trusted acceptance supersedes), which stay and who added them, and
// the reply that records the decision. It lives apart from
// issue_unpark_command.go so neither file grows past its file-size ratchet
// baseline.

// unparkLabelDrivenCommand answers `/hive approve` / `/hive decision` on a
// label-driven repo with label approval configured (R5): it removes only the
// park labels the hive itself added, adds the approval label unless an
// external needs-human remains, and says which labels it left alone and who
// added them. superseded lists the lifecycle bot's park labels an acceptance
// label on the issue lifts as well (parkLabelsSupersededByAcceptance).
func (c *Client) unparkLabelDrivenCommand(ctx context.Context, displayRepo, owner, repo string, issue *gh.Issue, candidate *gh.IssueComment, command unparkCommand, menu unparkMenu, superseded []labelAttribution, result *IssueUnparkSweepResult, audit func(IssueUnparkEvent)) (bool, error) {
	number := issue.GetNumber()
	labels := issueLabelNames(issue.Labels)
	events, err := c.listIssueLabelEvents(ctx, owner, repo, number)
	if err != nil {
		return false, err
	}
	var removed []string
	var kept []string
	var stageLabels []string
	acknowledge := true
	var supersededNames, supersededNotes []string
	for _, a := range superseded {
		if err := c.removeIssueLabel(ctx, owner, repo, number, a.Label); err != nil {
			return false, err
		}
		supersededNames = append(supersededNames, a.Label)
		supersededNotes = append(supersededNotes, a.String())
	}
	for _, label := range labels {
		if !c.isParkingLabel(label) || labelPresent(supersededNames, label) {
			continue
		}
		ev, ok := lastLabeledEvent(events, label)
		if c.hasNeedsHumanLabel([]string{label}) {
			// A label-driven repo's lifecycle bot owns `needs-human`
			// (hivecommons/hive#10537 R5): only the hive's own lifts here.
			outcome := c.needsHumanOutcome(ctx, owner, repo, number, events)
			if outcome.lift && outcome.applier == stageengine.NeedsHumanApplierHive {
				if err := c.removeIssueLabel(ctx, owner, repo, number, label); err != nil {
					return false, err
				}
				removed = append(removed, label)
				continue
			}
			// A retained lifecycle park still needs a person. Adding an ack
			// would contradict it and the stage engine would clear the ack.
			acknowledge = false
			note := fmt.Sprintf("`%s`", label)
			if ok {
				note = labelAttribution{Label: label, Actor: safeGetLogin(ev.Actor)}.String()
			}
			kept = append(kept, note)
			continue
		}
		if !ok || !c.isHiveAccount(ev.Actor) {
			kept = append(kept, labelAttribution{Label: label, Actor: safeGetLogin(ev.Actor)}.String())
			continue
		}
		if stagelabels.IsStageLabel(label) {
			// The stage park label is the stage engine's to lift (below).
			stageLabels = append(stageLabels, label)
			continue
		}
		if err := c.removeIssueLabel(ctx, owner, repo, number, label); err != nil {
			return false, err
		}
		removed = append(removed, label)
	}
	for _, label := range c.unparkDoneVerdictLabels() {
		if !labelPresent(labels, label) {
			continue
		}
		if ev, ok := lastLabeledEvent(events, label); !ok || !c.isHiveAccount(ev.Actor) {
			kept = append(kept, labelAttribution{Label: label, Actor: safeGetLogin(ev.Actor)}.String())
			continue
		}
		if err := c.removeIssueLabel(ctx, owner, repo, number, label); err != nil {
			return false, err
		}
		removed = append(removed, label)
	}
	if labelPresent(removed, LikelyDoneLabel) {
		if err := c.recordVerifiedOpen(ctx, owner, repo, number, labels); err != nil {
			return false, err
		}
	}
	// The engine re-derives the stage from the labels left behind, so a kept
	// park label (a person's or a lifecycle bot's `needs-human`) re-parks the
	// issue at the same stage (hivecommons/hive#12715).
	stayingStage := unparkStageThatStays(displayRepo, number, labels, slices.Concat(removed, supersededNames), stageLabels, acknowledge, c.issueAuthorTrusted(issue))
	if acknowledge && !labelPresent(labels, HumanAckLabel) {
		if _, _, err := c.client.Issues.AddLabelsToIssue(ctx, owner, repo, number, []string{HumanAckLabel}); err != nil {
			return false, fmt.Errorf("adding %s to %s/%s#%d: %w", HumanAckLabel, owner, repo, number, err)
		}
		c.recordWriteAudit(AuditActionHiveLabelApplied, hiveWriteMeta(),
			WriteTarget{Repo: owner + "/" + repo, Number: number}, "label", HumanAckLabel)
	}
	actor := safeGetLogin(candidate.GetUser())
	// Only a stage label the issue no longer carries once the engine has
	// run is reported as removed (projectbluefin/website#926).
	var lifting []string
	for _, label := range stageLabels {
		if !strings.EqualFold(label, stayingStage) {
			lifting = append(lifting, label)
		}
	}
	gone, lingering, err := c.submitUnparkAndVerify(ctx, c.IssueStageRef(owner+"/"+repo, number), actor, lifting)
	if err != nil {
		return false, err
	}
	removed = append(removed, gone...)
	decision := unparkCommandDecisionTextFor(command, menu)
	reply := renderUnparkLabelDrivenAcceptedReply(actor, decision, removed, kept, stayingStage, lingering, acknowledge)
	if len(supersededNotes) > 0 {
		reply += fmt.Sprintf("\n\nAlso removed %s, superseded by the acceptance label as this repository's configuration allows.", strings.Join(supersededNotes, ", "))
	}
	if note := c.unparkIssueFilterNote(labels, slices.Concat(removed, supersededNames)); note != "" {
		reply += "\n\n" + note
	}
	if command.treatedAsDecision {
		reply += "\n\n" + unparkApproveAsDecisionNote
	}
	if err := c.postIssueDecisionReply(ctx, owner, repo, number, candidate.GetID(), reply); err != nil {
		return false, err
	}
	event := IssueUnparkEvent{Repo: displayRepo, Number: number, Actor: actor, Decision: decision, CommentURL: candidate.GetHTMLURL(), Command: string(command.Kind)}
	result.Unparked = append(result.Unparked, event)
	if audit != nil {
		audit(event)
	}
	return true, nil
}

// unparkStageThatStays returns the stage label among stageLabels that the
// issue still derives once the un-park has removed removed and, when
// acknowledge is set, applied approved-direction, or "" when the park
// lifts. The ack is only counted when it is really applied: a kept
// `needs-human` withholds it, and the engine reads a plain `needs-human`
// as a 045 park but a `needs-human` beside the ack as held human work
// (hivecommons/hive#16579), so seeding the ack unconditionally would
// misreport a kept park as lifted. authorTrusted is issueAuthorTrusted for
// the issue, so the prediction derives 010/015 as the sweep will
// (hivecommons/hive#13298).
func unparkStageThatStays(displayRepo string, number int, labels, removed, stageLabels []string, acknowledge, authorTrusted bool) string {
	if len(stageLabels) == 0 {
		return ""
	}
	var after []string
	if acknowledge {
		after = append(after, HumanAckLabel)
	}
	for _, label := range labels {
		if !labelPresent(removed, label) && !labelPresent(stageLabels, label) {
			after = append(after, label)
		}
	}
	stage, _, _ := IssueStageFor(IssueStageInput{Repo: displayRepo, Number: number, Labels: after, AuthorTrusted: authorTrusted}, nil)
	if stage == stagelabels.None {
		return ""
	}
	for _, label := range stageLabels {
		if strings.EqualFold(label, stage.Label()) {
			return label
		}
	}
	return ""
}

func renderUnparkLabelDrivenAcceptedReply(actor, decision string, removed, kept []string, stayingStage string, lingering []string, acknowledge bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n"+unparkLabelDrivenAcceptedReplyLead+"%s. Decision: %s\n\n", unparkAcceptedMarker, actor, decision)
	if acknowledge {
		fmt.Fprintf(&b, "`%s` is applied", HumanAckLabel)
	} else {
		fmt.Fprintf(&b, "`%s` is not applied while `needs-human` remains", HumanAckLabel)
	}
	if len(removed) > 0 {
		fmt.Fprintf(&b, " and Hive's own %s removed", quoteLabels(removed))
	}
	b.WriteString(".")
	if len(kept) > 0 {
		fmt.Fprintf(&b, " Left in place: %s.", strings.Join(kept, ", "))
	}
	if stayingStage != "" {
		if strings.EqualFold(stayingStage, stagelabels.Excluded.Label()) {
			// 005 is derived bookkeeping, not the park: the issue is out of
			// the pipeline because of what its stage reason names (a hold, a
			// blocker, the issue filter, a standing-meta rule), and deleting
			// the stage would not admit it — the next sweep re-derives it.
			fmt.Fprintf(&b, " `%s` stays: the issue is outside the pipeline for now, and its stage reason names why (a hold, a blocker, the issue filter or a standing meta issue). Removing this stage would not admit it - Hive derives it again on the next sweep - so lift what the reason names instead.", stayingStage)
		} else {
			fmt.Fprintf(&b, " `%s` stays: a label left on the issue still parks it for a person, so agents will not pick it up until that label is removed.", stayingStage)
		}
	}
	if len(lingering) > 0 {
		fmt.Fprintf(&b, " %s is still on the issue: Hive's stage writer did not take it off, so the issue still reads as parked until it is removed.", quoteLabelsProse(lingering))
	}
	b.WriteString(" Any `hold` label is left exactly as it was.")
	return b.String()
}
