package slack

import (
	"errors"
	"fmt"

	"github.com/slack-go/slack"
)

// apiError wraps an error from a Slack Web API call as "slack <call>: …".
// On missing_scope it names the scopes Slack asked for, which
// SlackErrorResponse.Error leaves out, so the admin can see what to add.
func apiError(call string, err error) error {
	if se, ok := errors.AsType[slack.SlackErrorResponse](err); ok && se.Needed != "" {
		err = scopeError{se}
	}
	return fmt.Errorf("slack %s: %w", call, err)
}

type scopeError struct{ resp slack.SlackErrorResponse }

func (e scopeError) Error() string { return fmt.Sprintf("%s (needed: %s)", e.resp.Err, e.resp.Needed) }

func (e scopeError) Unwrap() error { return e.resp }

func isMissingScope(err error) bool {
	se, ok := errors.AsType[slack.SlackErrorResponse](err)
	return ok && se.Err == "missing_scope"
}
