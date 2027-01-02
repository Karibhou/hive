package github

import (
	"context"
	"strings"
	"testing"
	"time"
)

// hivecommons/hive#29654, seen on projectbluefin/documentation#2109: on a
// label-driven repo a maintainer posted `/hive decision Option D` and added
// `triage/accepted` a second later. The hive answered only the label ("Hive
// goes with its recommendation"), and a second decision posted after that
// release got no reply either.

func ldSweep(t *testing.T, c *Client, policy LabelApprovalPolicy, passes int) (decisions []IssueUnparkEvent, approvals []IssueLabelApprovalEvent) {
	t.Helper()
	for range passes {
		if _, err := c.SweepIssueUnparkCommands(context.Background(), IssueUnparkSweepOptions{
			LabelDriven:        func(string) bool { return true },
			LabelApproval:      laPolicyFn(policy, policy.Enabled()),
			Audit:              func(e IssueUnparkEvent) { decisions = append(decisions, e) },
			LabelApprovalAudit: func(e IssueLabelApprovalEvent) { approvals = append(approvals, e) },
		}); err != nil {
			t.Fatalf("sweep: %v", err)
		}
	}
	return decisions, approvals
}

// A decision waiting beside the acceptance label releases the issue on the
// decision, not on the recommendation.
func TestLabelDrivenDecisionAnsweredBeforeAcceptanceLabel(t *testing.T) {
	issue := laIssue(60, "needs-decision", "triage/accepted")
	issue.Comments = []unparkWireComment{humanComment(6001, laTriager, "/hive decision Option D: build the list here")}
	c, rec := laServer(t, []unparkWireIssue{issue})
	rec.timelines[60] = []unparkWireTimelineEvent{
		labeledAt(1, laHive, "needs-decision", laBase),
		labeledAt(2, laTriager, "triage/accepted", laBase.Add(time.Minute)),
	}
	decisions, approvals := ldSweep(t, c, laPolicy(), 1)

	if len(decisions) != 1 || decisions[0].Actor != laTriager || !strings.Contains(decisions[0].Decision, "Option D") {
		t.Fatalf("expected one audited decision, got %+v", decisions)
	}
	if len(approvals) != 0 {
		t.Fatalf("the label must not approve the recommendation over a decision, got %+v", approvals)
	}
	if len(rec.posted[60]) != 1 {
		t.Fatalf("expected one reply, got %v", rec.posted[60])
	}
	reply := rec.posted[60][0]
	for _, want := range []string{unparkReplyMarkerPrefix + "6001 ", unparkAcceptedMarker, "Option D"} {
		if !strings.Contains(reply, want) {
			t.Errorf("reply missing %q:\n%s", want, reply)
		}
	}
	if strings.Contains(reply, "goes with its recommendation") {
		t.Errorf("reply claims the recommendation was accepted:\n%s", reply)
	}
	if !labelPresent(rec.removed[60], "needs-decision") || !labelPresent(rec.added[60], HumanAckLabel) {
		t.Fatalf("the decision must release the issue: removed %v added %v", rec.removed[60], rec.added[60])
	}
}

// The lifecycle bot's park label the acceptance supersedes comes off with the
// decision as well; otherwise it would keep the issue parked for good.
func TestLabelDrivenDecisionLiftsSupersededLifecyclePark(t *testing.T) {
	issue := laIssue(61, "needs-human", "needs-decision", "triage/accepted")
	issue.Comments = []unparkWireComment{humanComment(6101, laWriter, "/hive decision go with B")}
	c, rec := laServer(t, []unparkWireIssue{issue})
	rec.timelines[61] = []unparkWireTimelineEvent{
		labeledAt(1, laOtherBot, "needs-human", laBase),
		labeledAt(2, laHive, "needs-decision", laBase.Add(time.Minute)),
		labeledAt(3, laTriager, "triage/accepted", laBase.Add(2*time.Minute)),
	}
	ldSweep(t, c, laSupersedePolicy(), 1)

	if !labelPresent(rec.removed[61], "needs-human") || !labelPresent(rec.removed[61], "needs-decision") {
		t.Fatalf("expected both park labels removed, got %v", rec.removed[61])
	}
	if !labelPresent(rec.added[61], HumanAckLabel) {
		t.Fatalf("expected %s, added %v", HumanAckLabel, rec.added[61])
	}
	if len(rec.posted[61]) != 1 || !strings.Contains(rec.posted[61][0], "`needs-human` (added by @"+laOtherBot+"), superseded by the acceptance label") {
		t.Fatalf("reply must say whose label went, got %v", rec.posted[61])
	}
}

// A person's park label still withholds the release, label or no label.
func TestLabelDrivenDecisionKeepsPersonsPark(t *testing.T) {
	issue := laIssue(62, "needs-human", "needs-decision", "triage/accepted")
	issue.Comments = []unparkWireComment{humanComment(6201, laWriter, "/hive decision go with B")}
	c, rec := laServer(t, []unparkWireIssue{issue})
	rec.timelines[62] = []unparkWireTimelineEvent{
		labeledAt(1, laWriter, "needs-human", laBase),
		labeledAt(2, laHive, "needs-decision", laBase.Add(time.Minute)),
		labeledAt(3, laTriager, "triage/accepted", laBase.Add(2*time.Minute)),
	}
	ldSweep(t, c, laSupersedePolicy(), 1)

	if labelPresent(rec.removed[62], "needs-human") || labelPresent(rec.added[62], HumanAckLabel) {
		t.Fatalf("a person's needs-human must stay: removed %v added %v", rec.removed[62], rec.added[62])
	}
	if len(rec.posted[62]) != 1 || !strings.Contains(rec.posted[62][0], unparkReplyMarkerPrefix+"6201 ") {
		t.Fatalf("the decision must still be answered, got %v", rec.posted[62])
	}
}

// releasedByLabel is an issue an acceptance label already released.
func releasedByLabel(number int, commenter, body string) unparkWireIssue {
	issue := laIssue(number, "triage/accepted", HumanAckLabel)
	release := humanComment(int64(number*100+1), laHive, labelApprovalMarker(2)+"\nApproved via `triage/accepted`.")
	issue.Comments = []unparkWireComment{release, humanComment(int64(number*100+2), commenter, body)}
	issue.CommentCount = len(issue.Comments)
	return issue
}

func TestLabelDrivenDecisionAfterReleaseIsRecordedOnce(t *testing.T) {
	for _, commenter := range []string{laTriager, laWriter} {
		t.Run(commenter, func(t *testing.T) {
			c, rec := laServer(t, []unparkWireIssue{releasedByLabel(63, commenter, "/hive decision Option D, not A")})
			rec.postAuthor = laHive
			decisions, _ := ldSweep(t, c, laPolicy(), 2)

			if len(decisions) != 1 || decisions[0].Actor != commenter || !strings.Contains(decisions[0].Decision, "Option D, not A") {
				t.Fatalf("expected one audited decision over two passes, got %+v", decisions)
			}
			if len(rec.posted[63]) != 1 || !strings.Contains(rec.posted[63][0], unparkReplyMarkerPrefix+"6302 ") || !strings.Contains(rec.posted[63][0], unparkLiftedDecisionReplyLead+commenter) {
				t.Fatalf("expected one direction reply, got %v", rec.posted[63])
			}
			if len(rec.removed[63]) != 0 {
				t.Fatalf("a released issue has no park label to remove, removed %v", rec.removed[63])
			}
		})
	}
}

func TestLabelDrivenDecisionAfterReleaseLeftAlone(t *testing.T) {
	neverReleased := laIssue(64, "triage/accepted", HumanAckLabel)
	neverReleased.Comments = []unparkWireComment{humanComment(6402, laWriter, "/hive decision do it differently")}
	neverReleased.CommentCount = 1
	forged := releasedByLabel(64, laWriter, "/hive decision do it differently")
	forged.Comments[0].User = wireUser{Login: laReader}

	cases := []struct {
		name   string
		issue  unparkWireIssue
		policy LabelApprovalPolicy
	}{
		{"no write or triage access", releasedByLabel(64, laReader, "/hive decision ship it"), laPolicy()},
		{"the hive never released it", neverReleased, laPolicy()},
		{"release comment not by the hive", forged, laPolicy()},
		{"label approval not configured", releasedByLabel(64, laWriter, "/hive decision ship it"), LabelApprovalPolicy{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := laServer(t, []unparkWireIssue{tc.issue})
			decisions, _ := ldSweep(t, c, tc.policy, 1)
			if len(rec.posted[64]) != 0 || len(rec.added[64]) != 0 || len(decisions) != 0 {
				t.Fatalf("expected no write: posted %v added %v audited %+v", rec.posted[64], rec.added[64], decisions)
			}
		})
	}
}
