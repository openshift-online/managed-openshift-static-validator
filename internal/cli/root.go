// Package cli implements the command-line interface for mosv.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/openshift-online/managed-openshift-static-validator/internal"
	"github.com/openshift-online/managed-openshift-static-validator/internal/checks"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers/aws"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

// OutputFormat represents the different output formats supported
type OutputFormat string

const (
	OutputFormatChecks   OutputFormat = "checks"
	OutputFormatFailures OutputFormat = "failures"
	OutputFormatDebug    OutputFormat = "debug"
)

// CheckType represents the different types of checks available
type CheckType string

const (
	CheckTypeNetwork CheckType = "network"
	CheckTypeDNS     CheckType = "dns"
)

// RootCmd represents the base command when called without any subcommands
var RootCmd = &cobra.Command{
	Use:   "mosv",
	Short: "Managed OpenShift Static Validator",
	Long: `Verifies if the VPC setup for the cluster is valid.
AWS configuration must be setup to access the cluster's AWS account.`,
	Version: "1.0.0",
}

// validateCmd represents the validate command
var validateCmd = &cobra.Command{
	Use:   "validate [cluster-id]",
	Short: "Validate cluster configuration",
	Long: `Validates the static configuration for an OpenShift cluster.
Supports network and DNS validation checks for AWS-based clusters.`,
	Args: cobra.ExactArgs(1),
	RunE: runValidate,
}

var (
	outputFormat OutputFormat = OutputFormatChecks
	checkTypes   []CheckType  = []CheckType{CheckTypeNetwork, CheckTypeDNS}
	verbosity    int          = 0
)

func init() {
	// Add validate command
	RootCmd.AddCommand(validateCmd)

	// Output format flag
	validateCmd.Flags().VarP(&outputFormatValue{&outputFormat}, "format", "f",
		"Output format (checks, failures, debug)")

	// Check types flag
	validateCmd.Flags().Var(&checkTypesValue{&checkTypes}, "checks",
		"Checks to run (network, dns)")

	// Verbosity flags
	validateCmd.Flags().CountVarP(&verbosity, "verbose", "v", "Increase verbosity")
	validateCmd.Flags().BoolP("quiet", "q", false, "Quiet mode")

	// Set up logging
	setupLogging()
}

func setupLogging() {
	// Configure zerolog
	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr})

	// Set initial log level
	zerolog.SetGlobalLevel(zerolog.WarnLevel)
}

func runValidate(cmd *cobra.Command, args []string) error {
	clusterID := args[0]
	if clusterID == "" {
		return fmt.Errorf("must set a cluster ID to proceed")
	}

	// Set log level based on verbosity
	quiet, _ := cmd.Flags().GetBool("quiet")
	if quiet {
		zerolog.SetGlobalLevel(zerolog.ErrorLevel)
	} else {
		switch verbosity {
		case 0:
			zerolog.SetGlobalLevel(zerolog.WarnLevel)
		case 1:
			zerolog.SetGlobalLevel(zerolog.InfoLevel)
		default:
			zerolog.SetGlobalLevel(zerolog.DebugLevel)
		}
	}

	ctx := context.Background()

	// Get cluster information using OCM CLI
	log.Info().Str("cluster_id", clusterID).Msg("Fetching cluster information")
	clusterInfo, err := gatherers.GetInfo(clusterID)
	if err != nil {
		return fmt.Errorf("failed to get cluster info: %w", err)
	}

	// Validate cloud provider
	if clusterInfo.CloudProvider != "aws" {
		return fmt.Errorf("this check only works for AWS clusters, not: %s", clusterInfo.CloudProvider)
	}

	// Gather AWS data
	log.Info().Msg("Gathering AWS data")
	awsData, err := aws.Gather(ctx, clusterInfo)
	if err != nil {
		return fmt.Errorf("failed to gather AWS data: %w", err)
	}

	// Handle different output formats
	switch outputFormat {
	case OutputFormatDebug:
		return outputDebug(awsData)
	case OutputFormatChecks, OutputFormatFailures:
		return runChecks(clusterInfo, awsData, outputFormat == OutputFormatFailures)
	default:
		return fmt.Errorf("unsupported output format: %s", outputFormat)
	}
}

func outputDebug(awsData *aws.AWSClusterData) error {
	jsonData, err := json.MarshalIndent(awsData, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal AWS data: %w", err)
	}
	fmt.Println(string(jsonData))
	return nil
}

func runChecks(clusterInfo *gatherers.Info, awsData *aws.AWSClusterData, failuresOnly bool) error {
	var allResults []internal.Result

	// Create and run checks based on configured check types
	for _, checkType := range checkTypes {
		switch checkType {
		case CheckTypeNetwork:
			networkChecker := checks.NewClusterNetwork(clusterInfo, awsData)
			results := networkChecker.Verify()
			allResults = append(allResults, results...)

		case CheckTypeDNS:
			dnsChecker := checks.NewHostedZoneChecks(awsData)
			results := dnsChecker.Verify()
			allResults = append(allResults, results...)
		}
	}

	// Filter results if only failures requested
	if failuresOnly {
		var filteredResults []internal.Result
		for _, result := range allResults {
			if result.Severity != internal.SeverityOK {
				filteredResults = append(filteredResults, result)
			}
		}
		allResults = filteredResults
	}

	// Display results
	for _, result := range allResults {
		fmt.Println(result.String())
	}

	return nil
}

// Custom flag value types for better CLI experience

type outputFormatValue struct {
	value *OutputFormat
}

func (o *outputFormatValue) String() string {
	if o.value == nil {
		return string(OutputFormatChecks)
	}
	return string(*o.value)
}

func (o *outputFormatValue) Set(value string) error {
	switch value {
	case "checks":
		*o.value = OutputFormatChecks
	case "failures":
		*o.value = OutputFormatFailures
	case "debug":
		*o.value = OutputFormatDebug
	default:
		return fmt.Errorf("invalid output format: %s (valid values: checks, failures, debug)", value)
	}
	return nil
}

func (o *outputFormatValue) Type() string {
	return "OutputFormat"
}

type checkTypesValue struct {
	value *[]CheckType
}

func (c *checkTypesValue) String() string {
	if c.value == nil || len(*c.value) == 0 {
		return "network,dns"
	}
	result := ""
	for i, check := range *c.value {
		if i > 0 {
			result += ","
		}
		result += string(check)
	}
	return result
}

func (c *checkTypesValue) Set(value string) error {
	// Split by comma and validate each check type
	checks := []CheckType{}
	for _, check := range splitComma(value) {
		switch check {
		case "network":
			checks = append(checks, CheckTypeNetwork)
		case "dns":
			checks = append(checks, CheckTypeDNS)
		default:
			return fmt.Errorf("invalid check type: %s (valid values: network, dns)", check)
		}
	}
	*c.value = checks
	return nil
}

func (c *checkTypesValue) Type() string {
	return "CheckTypes"
}

// Helper function to split comma-separated values
func splitComma(s string) []string {
	var result []string
	for _, item := range strings.Split(s, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}
