package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/bradmwilliams/jira-playpen/pkg/jira"
	"github.com/spf13/cobra"
	"k8s.io/klog/v2"
	"sigs.k8s.io/prow/pkg/flagutil"
)

type options struct {
	id, name    string
	prettyPrint bool
	jira        flagutil.JiraOptions
}

func (o *options) Run() error {
	rateLimitInfo := &jira.RateLimitInfo{Data: map[string]int{}}
	o.jira.CustomBackoff(rateLimitInfo.JiraBackoff)

	client, err := o.jira.Client()
	if err != nil {
		return fmt.Errorf("failed to create jira client: %v", err)
	}

	fieldList, _, _ := client.JiraClient().Field.GetList()

	nameToID := make(map[string]string)
	IDToName := make(map[string]string)
	for _, field := range fieldList {
		nameToID[field.Name] = field.ID
		IDToName[field.ID] = field.Name
	}

	if o.id != "" {
		printResult(map[string]string{"id": o.id, "name": IDToName[o.id]}, o.prettyPrint)
	} else if o.name != "" {
		printResult(map[string]string{"id": nameToID[o.name], "name": o.name}, o.prettyPrint)
	} else if o.prettyPrint {
		printResult(IDToName, o.prettyPrint)
	} else {
		return fmt.Errorf("no id, name, or pretty-print specified")
	}
	return nil
}

func printResult(data map[string]string, pretty bool) {
	var b []byte
	if pretty {
		b, _ = json.MarshalIndent(data, "", "  ")
	} else {
		b, _ = json.Marshal(data)
	}
	fmt.Println(fmt.Sprintf("%s", fmt.Sprintf("%s", b)))
}

func main() {
	opt := &options{}

	cmd := &cobra.Command{
		Run: func(cmd *cobra.Command, arguments []string) {
			if err := opt.Run(); err != nil {
				klog.Exitf("error: %v", err)
			}
		},
	}
	flagSet := cmd.Flags()
	flagSet.StringVarP(&opt.id, "id", "i", "", "Custom field id.")
	flagSet.StringVarP(&opt.name, "name", "n", "", "Custom field name.")
	flagSet.BoolVarP(&opt.prettyPrint, "pretty-print", "p", false, "Print results in json format.")

	goFlagSet := flag.NewFlagSet("prowflags", flag.ContinueOnError)
	opt.jira.AddFlags(goFlagSet)
	flagSet.AddGoFlagSet(goFlagSet)

	if err := cmd.Execute(); err != nil {
		klog.Exitf("error: %v", err)
	}
}
