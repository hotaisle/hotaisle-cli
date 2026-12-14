package cli

import (
	"bytes"
	"context"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/hotaisle/hotaisle-go"
	"github.com/urfave/cli/v3"
)

type commandError struct {
	kind string
	hint string
	err  error
}

func (e *commandError) Error() string { return e.err.Error() }
func (e *commandError) Unwrap() error { return e.err }

func problem(kind, hint string, err error) error {
	return &commandError{kind: kind, hint: hint, err: err}
}

func invalid(message string) error {
	return problem("invalid_arguments", "Run the command with --help for usage.", errors.New(message))
}

func usageError(ctx context.Context, cmd *cli.Command, err error, _ bool) error {
	return problem("invalid_arguments", "Run the command with --help for usage.", err)
}

func structuredOutput(cmd *cli.Command) bool {
	return cmd.Bool("json") || cmd.Bool("agent")
}

type errorDetails struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Hint       string `json:"hint,omitempty"`
	HTTPStatus int    `json:"http_status,omitzero"`
	Retryable  bool   `json:"retryable"`
}

func isInvalidResponseError(err error) bool {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if _, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*jsonv2.SemanticError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*jsonv1.SyntaxError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*jsonv1.UnmarshalTypeError](err); ok {
		return true
	}
	msg := err.Error()
	for _, marker := range []string{
		"API response body exceeds size limit",
		"multiple JSON values in body",
		"API key creation response is missing",
		"bare metal server power state response is missing",
		"bare metal server console response is missing",
		"purchase credits response is missing",
		"billing portal response is missing",
		"email authentication settings response is missing",
		"email login initiation returned an unexpected response",
		"email login response is missing",
		"email login wait returned an unexpected response",
		"email login completion returned an unexpected response",
		"invalid API token pair:",
		"automatic rebill ",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func describeError(err error) (errorDetails, int) {
	detail := errorDetails{Code: "error", Message: err.Error()}
	exit := 1
	if _, ok := errors.AsType[*strconv.NumError](err); ok {
		detail.Code, exit = "invalid_arguments", 2
		detail.Hint = "Run the command with --help for valid argument values."
	}
	if e, ok := errors.AsType[*commandError](err); ok {
		detail.Code, detail.Hint = e.kind, e.hint
		if e.kind == "invalid_arguments" || e.kind == "configuration" {
			exit = 2
		}
		if e.kind == "authentication" {
			exit = 3
		}
	}
	if _, ok := errors.AsType[*hotaisle.ValidationError](err); ok {
		detail.Code, exit = "invalid_arguments", 2
	}
	if e, ok := errors.AsType[*hotaisle.Error](err); ok {
		detail.HTTPStatus = e.StatusCode
		switch {
		case e.StatusCode < 200 || (e.StatusCode >= 300 && e.StatusCode < 400):
			detail.Code, exit = "invalid_response", 1
			detail.Message = fmt.Sprintf("invalid API response (status %d): unexpected HTTP status", e.StatusCode)
			detail.Hint = "The API returned unusable data. Check resource state before retrying a mutation; report persistent failures."
		case e.StatusCode == 401 || e.StatusCode == 403:
			detail.Code, exit = "authentication", 3
			if detail.Hint == "" {
				detail.Hint = "Run hotaisle login; check API token, SSH key, and team permissions."
			}
		case e.StatusCode == 404:
			detail.Code, exit = "not_found", 4
		case e.StatusCode == 409:
			detail.Code, exit = "conflict", 5
			if detail.Hint == "" {
				detail.Hint = "Check resource state and available capacity before trying again."
			}
		case e.StatusCode == 429 || e.StatusCode >= 500:
			detail.Code, exit, detail.Retryable = "temporary_failure", 6, true
			detail.Hint = "Retry read-only requests with backoff. Check whether a mutation succeeded before retrying it."
		case e.StatusCode == 400 || e.StatusCode == 422:
			detail.Code, exit = "invalid_arguments", 2
		}
	}
	if _, ok := errors.AsType[*hotaisle.CompatibilityError](err); ok {
		detail.Code, exit = "unsupported_api_version", 1
		detail.Hint = "Upgrade hotaisle to a version that supports this API server."
	}
	if isInvalidResponseError(err) {
		detail.Code, exit = "invalid_response", 1
		detail.Message = "invalid API response: unusable response data"
		detail.Hint = "The API returned unusable data. Check resource state before retrying a mutation; report persistent failures."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		detail.Code, exit = "timeout", 7
		detail.Hint = "Inspect resource state before retrying; a timeout does not cancel provisioning or billing."
	} else if errors.Is(err, context.Canceled) {
		detail.Code, exit = "canceled", 130
	} else if _, ok := errors.AsType[net.Error](err); ok {
		detail.Code, exit, detail.Retryable = "temporary_failure", 6, true
	}
	return detail, exit
}

func reportError(cmd *cli.Command, err error) int {
	detail, code := describeError(err)
	if cmd.Bool("json") {
		_ = writeJSON(cmd.ErrWriter, struct {
			Error errorDetails `json:"error"`
		}{detail})
		return code
	}
	if cmd.Bool("agent") {
		_ = writeMarkdown(cmd.ErrWriter, "Error", detail)
		return code
	}
	_, _ = fmt.Fprintf(cmd.ErrWriter, "Error: %s\n", terminalCell(detail.Message))
	if validation, ok := errors.AsType[*hotaisle.ValidationError](err); ok {
		for _, field := range validation.Fields {
			if field.Detail == "" || strings.Contains(detail.Message, field.Detail) {
				continue
			}
			if field.Pointer != "" {
				_, _ = fmt.Fprintf(cmd.ErrWriter, "  %s: %s\n", terminalCell(field.Pointer), terminalCell(field.Detail))
			} else {
				_, _ = fmt.Fprintf(cmd.ErrWriter, "  %s\n", terminalCell(field.Detail))
			}
		}
	}
	if detail.Hint != "" {
		_, _ = fmt.Fprintln(cmd.ErrWriter, detail.Hint)
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func (app *App) writer() io.Writer {
	if app.AppCli != nil && app.AppCli.Writer != nil {
		return app.AppCli.Writer
	}
	return os.Stdout
}

func (app *App) printResult(value any) error {
	if app.AppCli != nil && app.AppCli.Bool("json") {
		return writeJSON(app.writer(), value)
	}
	if app.AppCli != nil && app.AppCli.Bool("agent") {
		return writeMarkdown(app.writer(), "Result", value)
	}
	return writeText(app.writer(), value)
}

// Use the existing JSON contract as the data source for every presentation.
// This preserves field omission rules, zero values, and exact numeric types.
func resultValue(value any) (jsontext.Value, error) {
	var out bytes.Buffer
	if err := writeJSON(&out, value); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

func (app *App) success(message string) error {
	if app.AppCli != nil && structuredOutput(app.AppCli) {
		return app.printResult(struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{true, message})
	}
	_, err := fmt.Fprintln(app.writer(), message)
	return err
}

func (app *App) emptyAvailability(resource, team string) error {
	return app.emptyResult("Availability", fmt.Sprintf("No %s are currently available for team %q.", resource, team), team)
}

func (app *App) printList[T any](items []T, message, team string) error {
	if len(items) == 0 {
		return app.emptyResult("Result", message, team)
	}
	return app.printResult(items)
}

func (app *App) emptyResult(title, message, team string) error {
	if app.AppCli != nil && app.AppCli.Bool("json") {
		return app.printResult([]any{})
	}
	if app.AppCli != nil && app.AppCli.Bool("agent") {
		return writeMarkdown(app.writer(), title, struct {
			Count   int    `json:"count"`
			Team    string `json:"team,omitempty"`
			Message string `json:"message"`
		}{0, team, message})
	}
	_, err := fmt.Fprintln(app.writer(), message)
	return err
}
