package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
)

// The seven operations, and no more. Anything else in the record belongs to the
// user or to the harness.
const (
	// OperationWhy sets the one line on why the user wants this.
	OperationWhy = "why"
	// OperationDoneWhen writes the whole done list.
	OperationDoneWhen = "done_when"
	// OperationStopWhen writes the whole stop list.
	OperationStopWhen = "stop_when"
	// OperationPlan writes the whole plan.
	OperationPlan = "plan"
	// OperationDecision adds one choice with its reason.
	OperationDecision = "decision"
	// OperationFailure adds one thing that went wrong with its cause.
	OperationFailure = "failure"
	// OperationPinResult points one done line at the result that proves it.
	OperationPinResult = "pin_result"
	// OperationStepDone marks one plan step done with the result that proves
	// it, which is the check mark the side panel draws.
	OperationStepDone = "step_done"
	// The three the turn loop answers before this tool is ever asked: the
	// model declaring one of its own stop lines has come true, and pinning or
	// unpinning a result so it stays in front of the model. They are named
	// here so the description tells the model they exist.
	OperationStopNow       = "stop_now"
	OperationPinEvidence   = "pin_evidence"
	OperationUnpinEvidence = "unpin_evidence"
)

// MaxLines is how many lines one list may hold, because a stop list or a plan
// longer than this is a job rather than a task. The done list has a tighter
// rule of its own in the record, record.MaxDoneLines, and this tool hands the
// record's refusal back word for word.
const MaxLines = 50

// Records is the record this tool writes through, which is the keeper in
// internal/record: the contract's Records, the one reading interface this tool
// and the job tool share, with Apply beside it here alone, because the update
// it writes is the record package's type and the contract must not import
// that package. Only these two methods are used, because every other way into
// a record belongs to the harness.
type Records interface {
	contract.Records
	// Apply writes the model's half of the record, all or nothing.
	Apply(ctx context.Context, update record.Update) error
}

// Settings is what the task tool needs to do its work.
type Settings struct {
	// Records is the record of the task running now.
	Records Records
}

// input is what the model writes when it calls this tool.
type input struct {
	// Operation says which of the seven this call is, in this tool's own
	// spelling, and is empty for a call that writes the goal's sections.
	Operation string
	// Why is the one line on why the user wants this.
	Why string
	// DoneWhen is the whole done list.
	DoneWhen []contract.DoneLine
	// StopWhen is the whole stop list.
	StopWhen []string
	// Plan is the whole plan, one line per step.
	Plan []string
	// Text is the choice or the thing that went wrong.
	Text string
	// Reason is why a choice was made.
	Reason string
	// Cause is why something went wrong.
	Cause string
	// Line is which done line to pin a result to, counting from one.
	Line int
	// Step is which plan step to mark done, counting from one.
	Step int
	// Result is the result to pin, or the result that proves the step, such as r7.
	Result string
	// Decision is the choice this call adds, with the reason it must carry.
	Decision *writtenPair
	// Failure is what went wrong, with the cause it must carry.
	Failure *writtenPair
}

// operationSections is the call that writes the goal's own sections — the why,
// the done list, the stop list and the plan — which is what a call that names
// no operation at all usually is.
const operationSections = ""

// Tool is the task tool.
type Tool struct {
	settings Settings
}

// New returns the task tool.
func New(settings Settings) *Tool {
	return &Tool{settings: settings}
}

// Spec is what the model is told about this tool.
func (tool *Tool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name: contract.ToolTask,
		Description: "Writes the task record: the why, the done list, the stop list, the plan, a decision with its reason, " +
			"a failure with its cause, a result pinned to its done line, or a plan step marked done.",
		Fields: []contract.ToolField{
			{Name: "operation", Type: "string", Description: "Omit (or use \"setup\") to write why, done_when, stop_when, and plan together in one call; or one of why, done_when, stop_when, plan, decision, failure, pin_result, step_done; or stop_now, pin_evidence, unpin_evidence, which the harness answers at once."},
			{Name: "why", Type: "string", Description: "The one line on why the user wants this, written once (the text field is taken for it too)."},
			{Name: "done_when", Type: "array", Description: "The whole done list, at most five lines, each a plain string; its proof is pinned later with pin_result, once a result you hold proves it. A line only your answer to the user can prove is an object with text and the result \"reply\". More than five lines is a job."},
			{Name: "stop_when", Type: "array", Description: "The whole stop list, one line each."},
			{Name: "plan", Type: "array", Description: "The whole plan, one line per step, in order."},
			{Name: "text", Type: "string", Description: "The choice, or the thing that went wrong."},
			{Name: "reason", Type: "string", Description: "Why the choice was made."},
			{Name: "cause", Type: "string", Description: "Why the thing went wrong."},
			{Name: "line", Type: "integer", Description: "Which done line to pin a result to, counting from one."},
			{Name: "step", Type: "integer", Description: "With step_done, which plan step is finished, counting from one. Always pass result too (such as r7); do not call step_done again for a step already marked on your first line or on a tool call."},
			{Name: "result", Type: "string", Description: "The result to pin, or the result that proves the step, such as r7."},
		},
		Classes: []contract.PermissionClass{contract.ClassWrite},
	}
}

// Run writes one change into the record, through the record's own rules.
func (tool *Tool) Run(ctx context.Context, written json.RawMessage) (contract.ToolOutput, error) {
	asked, err := readInput(written)
	if err != nil {
		return contract.ToolOutput{}, err
	}
	if tool.settings.Records == nil {
		return contract.ToolOutput{}, errors.New("this tool has no record behind it, so wire the record in before using it")
	}

	update, err := tool.updateFor(asked)
	if err != nil {
		return contract.ToolOutput{}, err
	}
	if err := tool.settings.Records.Apply(ctx, update); err != nil {
		return contract.ToolOutput{}, fmt.Errorf("the record refused this change: %w", err)
	}
	return contract.ToolOutput{Text: theResult(update) + tool.whatTheProofSays(update)}, nil
}

// whatTheProofSays is one line for every result the update named as proof,
// the line the record keeps for it, so the model sees what it pinned or
// marked without reading it back: the fifth game build's play-test task
// pinned four done lines and then spent three rounds reading the four
// results to find that none of them proved anything.
func (tool *Tool) whatTheProofSays(update record.Update) string {
	named := []string{}
	for _, line := range update.DoneWhen {
		if line.ResultID != "" {
			named = append(named, line.ResultID)
		}
	}
	if update.StepDone != nil && update.StepDone.ResultID != "" {
		named = append(named, update.StepDone.ResultID)
	}
	if len(named) == 0 {
		return ""
	}
	summaries := map[string]string{}
	for _, result := range tool.settings.Records.Record().Work.Results {
		summaries[result.ID] = result.Summary
	}
	said := strings.Builder{}
	for _, id := range named {
		if summary, held := summaries[id]; held {
			said.WriteString(id + " says: " + summary + "\n")
		}
	}
	return said.String()
}

// theChangeMade is the update one call made, written in the model's own field
// names. The whole update comes back as the result, so that "read r2" fetches
// the change itself rather than a sentence about it.
type theChangeMade struct {
	// Why is the one line on why the user wants this.
	Why string `json:"why,omitempty"`
	// DoneWhen is the whole done list.
	DoneWhen []theDoneLineMade `json:"done_when,omitempty"`
	// StopWhen is the whole stop list.
	StopWhen []string `json:"stop_when,omitempty"`
	// Plan is the whole plan, one line per step.
	Plan []string `json:"plan,omitempty"`
	// Decision is the choice this call added, with its reason.
	Decision *writtenPair `json:"decision,omitempty"`
	// Failure is what went wrong, with its cause.
	Failure *writtenPair `json:"failure,omitempty"`
	// StepDone is the plan step marked done, with the result that proves it.
	StepDone *stepMade `json:"step_done,omitempty"`
}

// stepMade is the plan step a write marked done, as the tool answers it.
type stepMade struct {
	// Step is which step, counting from one.
	Step int `json:"step"`
	// Result is the result that proves it.
	Result string `json:"result"`
}

// theDoneLineMade is one line of the done list as it comes back, under the
// names the model writes it in.
type theDoneLineMade struct {
	// Text is the line itself.
	Text string `json:"text"`
	// Done says the line is satisfied.
	Done bool `json:"done,omitempty"`
	// Result is the result that proves it, such as r7.
	Result string `json:"result,omitempty"`
	// UserReply is the user's own words standing in for a result.
	UserReply string `json:"user_reply,omitempty"`
}

// theResult is what the model reads back: one sentence naming every part of the
// record the call wrote, and the whole update as JSON under it.
func theResult(update record.Update) string {
	made, names := theChangeIn(update)
	written, err := json.Marshal(made)
	if err != nil {
		return fmt.Sprintf("the record's %s is written\n", strings.Join(names, ", "))
	}
	return fmt.Sprintf("the record's %s is written\n%s\n", strings.Join(names, ", "), written)
}

// theChangeIn turns the update into the shape that comes back and names the
// parts of the record it touched, in the order the record holds them.
func theChangeIn(update record.Update) (theChangeMade, []string) {
	made := theChangeMade{Why: update.Why, StopWhen: update.StopWhen, Plan: update.Plan}
	for _, line := range update.DoneWhen {
		made.DoneWhen = append(made.DoneWhen, theDoneLineMade{
			Text: line.Text, Done: line.Done, Result: line.ResultID, UserReply: line.UserReply,
		})
	}
	names := []string{}
	for _, part := range []struct {
		wrote bool
		name  string
	}{
		{update.Why != "", "why"},
		{len(update.DoneWhen) > 0, "done_when"},
		{len(update.StopWhen) > 0, "stop_when"},
		{len(update.Plan) > 0, "plan"},
		{update.Decision != nil, "decision"},
		{update.Failure != nil, "failure"},
		{update.StepDone != nil, "step_done"},
	} {
		if part.wrote {
			names = append(names, part.name)
		}
	}
	if update.Decision != nil {
		made.Decision = &writtenPair{Text: update.Decision.Text, Reason: update.Decision.Reason}
	}
	if update.Failure != nil {
		made.Failure = &writtenPair{Text: update.Failure.Text, Cause: update.Failure.Cause}
	}
	if update.StepDone != nil {
		made.StepDone = &stepMade{Step: update.StepDone.Number, Result: update.StepDone.ResultID}
	}
	return made, names
}

// updateFor turns one call into the update the record takes, which is the only
// shape the model can write a record in.
func (tool *Tool) updateFor(asked input) (record.Update, error) {
	switch asked.Operation {
	case OperationDecision:
		return record.Update{Decision: &record.NewDecision{Text: asked.Decision.Text, Reason: asked.Decision.Reason}}, nil
	case OperationFailure:
		return record.Update{Failure: &record.NewFailure{Text: asked.Failure.Text, Cause: asked.Failure.Cause}}, nil
	case OperationPinResult:
		return tool.pinResult(asked)
	case OperationStepDone:
		return record.Update{StepDone: &record.StepDone{Number: asked.Step, ResultID: asked.Result}}, nil
	default:
		return sectionsUpdate(asked), nil
	}
}

// pinResult marks one done line satisfied and points it at the result that
// proves it, by writing the whole done list back with that one line changed.
func (tool *Tool) pinResult(asked input) (record.Update, error) {
	lines := tool.settings.Records.Record().Goal.DoneWhen
	if len(lines) == 0 {
		return record.Update{}, fmt.Errorf("there is no done line numbered %d, because the done list is empty, so write the done list first with done_when",
			asked.Line)
	}
	if asked.Line < 1 || int(asked.Line) > len(lines) {
		return record.Update{}, fmt.Errorf("there is no done line numbered %d, and the done list has %d lines in it",
			asked.Line, len(lines))
	}
	lines[asked.Line-1].Done = true
	lines[asked.Line-1].ResultID = asked.Result
	lines[asked.Line-1].UserReply = ""
	return record.Update{DoneWhen: lines}, nil
}

// sectionsUpdate turns every section the call carries into one update, so a
// model that writes the why, the done list and the plan together is taken at
// its word rather than told to make three calls. A decision or a failure
// written in the same call rides along, because the forty-step fixture writes
// both that way and dropping one would lose what the model had learned.
func sectionsUpdate(asked input) record.Update {
	update := record.Update{
		Why:      strings.TrimSpace(asked.Why),
		DoneWhen: asked.DoneWhen,
		StopWhen: asked.StopWhen,
		Plan:     asked.Plan,
	}
	if asked.Decision != nil {
		update.Decision = &record.NewDecision{Text: asked.Decision.Text, Reason: asked.Decision.Reason}
	}
	if asked.Failure != nil {
		update.Failure = &record.NewFailure{Text: asked.Failure.Text, Cause: asked.Failure.Cause}
	}
	return update
}
