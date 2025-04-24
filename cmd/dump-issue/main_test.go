package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	jira2 "github.com/andygrunwald/go-jira"
)

type fakeJiraHTTPClient struct {
	handler func(*http.Request) *http.Response
}

func (c fakeJiraHTTPClient) Do(request *http.Request) (*http.Response, error) {
	return c.handler(request), nil
}

func newTestJiraClient(t *testing.T, handler func(*http.Request) *http.Response) *jira2.Client {
	t.Helper()

	client, err := jira2.NewClient(fakeJiraHTTPClient{handler: handler}, "https://jira.example.test")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func jsonResponse(body string, statusCode int) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestGetSFDCPropertiesMissingProperties(t *testing.T) {
	client := newTestJiraClient(t, func(*http.Request) *http.Response {
		return jsonResponse(`{"errorMessages":["Property not found"]}`, http.StatusNotFound)
	})

	got, err := GetSFDCProperties(client, "OCPBUGS-1")
	if err != nil {
		t.Fatalf("GetSFDCProperties: %v", err)
	}
	if got != (SFDCProperties{Count: 0, Links: ""}) {
		t.Fatalf("got %#v, want zero-valued SFDC properties", got)
	}
}

func TestGetSFDCPropertiesAllowsOneMissingProperty(t *testing.T) {
	client := newTestJiraClient(t, func(request *http.Request) *http.Response {
		switch request.URL.Path {
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-counter":
			return jsonResponse(`{"errorMessages":["The property sfdc-cases-counter does not exist."]}`, http.StatusNotFound)
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-links":
			return jsonResponse(`{"key":"sfdc-cases-links","value":{"value":"case-1 case-2"}}`, http.StatusOK)
		default:
			t.Errorf("unexpected request path %q", request.URL.Path)
			return jsonResponse(`{"errorMessages":["not found"]}`, http.StatusNotFound)
		}
	})

	got, err := GetSFDCProperties(client, "OCPBUGS-1")
	if err != nil {
		t.Fatalf("GetSFDCProperties: %v", err)
	}
	want := SFDCProperties{Count: 0, Links: "case-1 case-2"}
	if got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestGetSFDCProperties(t *testing.T) {
	client := newTestJiraClient(t, func(request *http.Request) *http.Response {
		switch request.URL.Path {
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-counter":
			return jsonResponse(`{"key":"sfdc-cases-counter","value":3}`, http.StatusOK)
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-links":
			return jsonResponse(`{"key":"sfdc-cases-links","value":"case-1 case-2"}`, http.StatusOK)
		default:
			t.Errorf("unexpected request path %q", request.URL.Path)
			return jsonResponse(`{"errorMessages":["not found"]}`, http.StatusNotFound)
		}
	})

	got, err := GetSFDCProperties(client, "OCPBUGS-1")
	if err != nil {
		t.Fatalf("GetSFDCProperties: %v", err)
	}
	want := SFDCProperties{Count: 3, Links: "case-1 case-2"}
	if got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestGetSFDCPropertiesPropagatesOtherErrors(t *testing.T) {
	client := newTestJiraClient(t, func(*http.Request) *http.Response {
		return jsonResponse(`{"errorMessages":["internal server error"]}`, http.StatusInternalServerError)
	})

	if _, err := GetSFDCProperties(client, "OCPBUGS-1"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestGetSFDCPropertiesRejectsUnexpectedValueTypes(t *testing.T) {
	client := newTestJiraClient(t, func(*http.Request) *http.Response {
		return jsonResponse(`{"key":"sfdc-cases-counter","value":"not-a-number"}`, http.StatusOK)
	})

	if _, err := GetSFDCProperties(client, "OCPBUGS-1"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestPropertyCountConvertsInterfaceValues(t *testing.T) {
	testCases := []struct {
		name  string
		value interface{}
		want  int
	}{
		{name: "float64", value: float64(3), want: 3},
		{name: "json number", value: json.Number("3"), want: 3},
		{name: "numeric string", value: "3", want: 3},
		{name: "value map", value: map[string]interface{}{"value": float64(3)}, want: 3},
		{name: "count map", value: map[string]interface{}{"count": "3"}, want: 3},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := propertyCount(&jira2.EntityProperty{Value: testCase.value})
			if err != nil {
				t.Fatalf("propertyCount: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("got %d, want %d", got, testCase.want)
			}
		})
	}
}

func TestPropertyLinksConvertsMapValues(t *testing.T) {
	property := &jira2.EntityProperty{
		Value: map[string]interface{}{"value": "case-1 case-2"},
	}

	got, err := propertyLinks(property)
	if err != nil {
		t.Fatalf("propertyLinks: %v", err)
	}
	if got != "case-1 case-2" {
		t.Fatalf("got %q, want %q", got, "case-1 case-2")
	}
}

type dumpedIssueOutput struct {
	Fields struct {
		SFDCCasesCounter interface{} `json:"customfield_10978"`
		SFDCCasesLinks   interface{} `json:"customfield_10979"`
	} `json:"fields"`
}

func newDumpIssueOptions(t *testing.T, endpoint string, decryptSFDCFields bool) *options {
	t.Helper()

	options := &options{decryptSFDCFields: decryptSFDCFields}
	flagSet := flag.NewFlagSet("dump-issue-test", flag.ContinueOnError)
	options.jira.AddFlags(flagSet)
	if err := flagSet.Parse([]string{"--jira-endpoint", endpoint}); err != nil {
		t.Fatalf("Parse Jira flags: %v", err)
	}
	return options
}

func runDumpIssue(t *testing.T, options *options, issue string) (dumpedIssueOutput, error) {
	t.Helper()

	originalStdout := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = writer

	runErr := options.Run(issue)
	writer.Close()
	output, readErr := io.ReadAll(reader)
	os.Stdout = originalStdout
	if readErr != nil {
		t.Fatalf("Read stdout: %v", readErr)
	}

	var dumpedIssue dumpedIssueOutput
	if err := json.Unmarshal(output, &dumpedIssue); err != nil {
		t.Fatalf("Unmarshal dumped issue: %v\noutput: %s", err, output)
	}
	return dumpedIssue, runErr
}

func TestRunDecryptsSFDCFieldsWhenEnabled(t *testing.T) {
	propertyRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/rest/api/2/issue/OCPBUGS-1":
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"key":"OCPBUGS-1","fields":{"%s":"encrypted"}}`, sfdcCasesCounter)
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-counter":
			propertyRequests++
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"key":"sfdc-cases-counter","value":3}`)
		case "/rest/api/3/issue/OCPBUGS-1/properties/sfdc-cases-links":
			propertyRequests++
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"key":"sfdc-cases-links","value":"case-1 case-2"}`)
		default:
			t.Errorf("unexpected request path %q", request.URL.Path)
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	options := newDumpIssueOptions(t, server.URL, true)
	dumpedIssue, err := runDumpIssue(t, options, "OCPBUGS-1")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if propertyRequests != 2 {
		t.Fatalf("got %d SFDC property requests, want 2", propertyRequests)
	}
	if got, ok := dumpedIssue.Fields.SFDCCasesCounter.(float64); !ok || got != 3 {
		t.Fatalf("got %#v, want SFDC count 3", dumpedIssue.Fields.SFDCCasesCounter)
	}
	if dumpedIssue.Fields.SFDCCasesLinks != "case-1 case-2" {
		t.Fatalf("got %#v, want SFDC links %q", dumpedIssue.Fields.SFDCCasesLinks, "case-1 case-2")
	}
}

func TestRunRetainsSFDCFieldsWhenDecryptionIsDisabled(t *testing.T) {
	propertyRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/rest/api/2/issue/OCPBUGS-1" {
			propertyRequests++
			t.Errorf("unexpected request path %q", request.URL.Path)
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(writer, `{"key":"OCPBUGS-1","fields":{"%s":"encrypted"}}`, sfdcCasesCounter)
	}))
	defer server.Close()

	options := newDumpIssueOptions(t, server.URL, false)
	dumpedIssue, err := runDumpIssue(t, options, "OCPBUGS-1")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if propertyRequests != 0 {
		t.Fatalf("got %d SFDC property requests, want 0", propertyRequests)
	}
	if dumpedIssue.Fields.SFDCCasesCounter != "encrypted" {
		t.Fatalf("got %#v, want encrypted value retained", dumpedIssue.Fields.SFDCCasesCounter)
	}
	if dumpedIssue.Fields.SFDCCasesLinks != nil {
		t.Fatalf("got %#v, want no SFDC links", dumpedIssue.Fields.SFDCCasesLinks)
	}
}
