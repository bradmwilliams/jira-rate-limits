package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"

	jira2 "github.com/andygrunwald/go-jira"
	"github.com/bradmwilliams/jira-playpen/pkg/jira"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"k8s.io/klog/v2"
	"sigs.k8s.io/prow/pkg/flagutil"
	prowJira "sigs.k8s.io/prow/pkg/jira"
)

type options struct {
	decryptSFDCFields bool
	jira              flagutil.JiraOptions
}

const (
	sfdcCasesCounter = "customfield_10978"
	sfdcCasesLinks   = "customfield_10979"
)

type SFDCProperties struct {
	Count int    `json:"count"`
	Links string `json:"links"`
}

// GetSFDCProperties gets the SFDC encrypted values for the specified issue
// "/rest/api/3/issue/{issueKey}/properties/sfdc-cases-counter"
// "/rest/api/3/issue/{issueKey}/properties/sfdc-cases-links"
func GetSFDCProperties(jc *jira2.Client, id string) (SFDCProperties, error) {
	sfdcProperties := SFDCProperties{}

	counter, err := GetIssueProperty(jc, id, "sfdc-cases-counter")
	if err != nil {
		if prowJira.JiraErrorStatusCode(err) != 404 {
			return SFDCProperties{}, err
		}
	} else {
		count, err := propertyCount(counter)
		if err != nil {
			return SFDCProperties{}, err
		}
		sfdcProperties.Count = count
	}

	links, err := GetIssueProperty(jc, id, "sfdc-cases-links")
	if err != nil {
		if prowJira.JiraErrorStatusCode(err) != 404 {
			return SFDCProperties{}, err
		}
	} else {
		linksValue, err := propertyLinks(links)
		if err != nil {
			return SFDCProperties{}, err
		}
		sfdcProperties.Links = linksValue
	}

	return sfdcProperties, nil
}

func propertyCount(property *jira2.EntityProperty) (int, error) {
	value, err := unwrapPropertyValue(property.Value, "value", "count")
	if err != nil {
		return 0, err
	}

	return countFromValue(value)
}

func countFromValue(value any) (int, error) {
	encodedValue, err := json.Marshal(value)
	if err != nil {
		return 0, fmt.Errorf("invalid value for SFDC count %v: %w", value, err)
	}

	var count int
	if err := json.Unmarshal(encodedValue, &count); err == nil {
		return count, nil
	}

	var countString string
	if err := json.Unmarshal(encodedValue, &countString); err != nil {
		return 0, fmt.Errorf("invalid value for SFDC count %v", value)
	}

	count, err = strconv.Atoi(countString)
	if err != nil {
		return 0, fmt.Errorf("invalid value for SFDC count %q: %w", countString, err)
	}
	return count, nil
}

func propertyLinks(property *jira2.EntityProperty) (string, error) {
	value, err := unwrapPropertyValue(property.Value, "value", "links")
	if err != nil {
		return "", err
	}

	links, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("unexpected value type for SFDC links: %T", property.Value)
	}
	return links, nil
}

func unwrapPropertyValue(value any, candidateKeys ...string) (any, error) {
	valueMap, ok := value.(map[string]any)
	if !ok {
		return value, nil
	}

	keys := make([]string, 0, len(valueMap))
	for key := range valueMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, candidateKey := range candidateKeys {
		if nestedValue, ok := valueMap[candidateKey]; ok {
			return nestedValue, nil
		}
	}

	return nil, fmt.Errorf("SFDC property object has none of the expected keys %v; found keys %v", candidateKeys, keys)
}

func GetIssueProperty(jc *jira2.Client, id, key string) (*jira2.EntityProperty, error) {
	apiEndpoint := fmt.Sprintf("/rest/api/3/issue/%s/properties/%s", id, key)
	req, err := jc.NewRequest("GET", apiEndpoint, nil)
	if err != nil {
		return nil, err
	}

	property := &jira2.EntityProperty{}
	resp, err := jc.Do(req, property)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return nil, prowJira.HandleJiraError(resp, err)
	}
	return property, nil
}

func (o *options) Run(issue string) error {
	rateLimitInfo := &jira.RateLimitInfo{Data: map[string]int{}}
	o.jira.CustomBackoff(rateLimitInfo.JiraBackoff)

	client, err := o.jira.Client()
	if err != nil {
		return fmt.Errorf("failed to create jira client: %v", err)
	}

	i, err := client.GetIssue(issue)
	if prowJira.JiraErrorStatusCode(err) == 403 {
		logrus.Warningf("Permissions error getting id %s; ignoring", issue)
		return nil
	}
	if prowJira.JiraErrorStatusCode(err) == 404 {
		logrus.Warningf("Invalid jira id %s; ignoring", issue)
		return nil
	}
	if err != nil {
		logrus.Errorf("Unexpected error occurred fetching jira ticket: %v", err)
		return err
	}

	if o.decryptSFDCFields {
		if i.Fields.Unknowns[sfdcCasesCounter] != nil && len(i.Fields.Unknowns[sfdcCasesCounter].(string)) > 0 {
			sfdcProperties, err := GetSFDCProperties(client.JiraClient(), issue)
			if prowJira.JiraErrorStatusCode(err) == 403 {
				logrus.Warningf("Permissions error getting SFDC Properties for issue %s; ignoring", issue)
				return nil
			}
			if err != nil {
				logrus.Errorf("Unexpected error occurred getting SFDC Properties: %v", err)
				return err
			}
			i.Fields.Unknowns[sfdcCasesCounter] = sfdcProperties.Count
			i.Fields.Unknowns[sfdcCasesLinks] = sfdcProperties.Links
		}
	}

	b, _ := json.MarshalIndent(i, "", "  ")
	fmt.Println(fmt.Sprintf("%s", fmt.Sprintf("%s", b)))

	return nil
}

func init() {
	// Log as JSON instead of the default ASCII formatter.
	logrus.SetFormatter(&logrus.JSONFormatter{})

	// Output to stdout instead of the default stderr
	// Can be any io.Writer, see below for File example
	logrus.SetOutput(os.Stdout)

	// Only log the warning severity or above.
	logrus.SetLevel(logrus.InfoLevel)
}

func main() {
	opt := &options{}

	cmd := &cobra.Command{
		Use:   "dump-issue <jira issue>",
		Short: "Dump Jira issue as JSON",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, arguments []string) {
			issue := arguments[0]
			if err := opt.Run(issue); err != nil {
				klog.Exitf("error: %v", err)
			}
		},
	}
	flagSet := cmd.Flags()
	flagSet.BoolVarP(&opt.decryptSFDCFields, "decrypt-sfdc-fields", "d", opt.decryptSFDCFields, "Decrypt SFDC fields.")
	prowFlagSet := flag.NewFlagSet("prowflags", flag.ContinueOnError)
	opt.jira.AddFlags(prowFlagSet)
	flagSet.AddGoFlagSet(prowFlagSet)

	flagSet.Set("jira-username", "brawilli@redhat.com")
	flagSet.Set("jira-password-file", "/home/brawilli/Development/Jira_UAT/prod")
	flagSet.Set("jira-endpoint", "https://redhat.atlassian.net")

	if err := cmd.Execute(); err != nil {
		klog.Exitf("error: %v", err)
	}
}
