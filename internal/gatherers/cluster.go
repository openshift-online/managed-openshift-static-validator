package gatherers

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"github.com/rs/zerolog/log"
)

// Type represents the different types of OpenShift clusters
type Type int

const (
	TypeOSD Type = iota
	TypeROSA
	TypeHypershift
)

func (ct Type) String() string {
	switch ct {
	case TypeOSD:
		return "OSD"
	case TypeROSA:
		return "ROSA"
	case TypeHypershift:
		return "Hypershift"
	default:
		return "Unknown"
	}
}

// Info contains the essential cluster information needed for validation
type Info struct {
	ID            string   `json:"cluster_id"`
	InfraName     string   `json:"cluster_infra_name"`
	Type          Type     `json:"cluster_type"`
	CloudProvider string   `json:"cloud_provider"`
	Subnets       []string `json:"subnets"`
	BaseDomain    *string  `json:"base_domain,omitempty"`
}

// InfoGatherer implements the Gatherer interface for cluster information
type InfoGatherer struct {
	ClusterID string
}

// NewInfoGatherer creates a new cluster info gatherer
func NewInfoGatherer(clusterID string) *InfoGatherer {
	return &InfoGatherer{ClusterID: clusterID}
}

// Gather implements the Gatherer interface to retrieve cluster information using OCM CLI
func (g *InfoGatherer) Gather(ctx context.Context) ([]Info, error) {
	info, err := getInfo(g.ClusterID)
	if err != nil {
		return nil, err
	}
	return []Info{*info}, nil
}

// GetInfo retrieves cluster information using the OCM CLI (convenience function)
func GetInfo(clusterID string) (*Info, error) {
	return getInfo(clusterID)
}

func getInfo(clusterID string) (*Info, error) {
	clusterJSON, err := getClusterJSON(clusterID)
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster JSON: %w", err)
	}

	internalID, ok := clusterJSON["id"].(string)
	if !ok {
		return nil, fmt.Errorf("could not extract cluster ID from response")
	}

	// Extract subnet IDs
	subnets, err := extractSubnets(clusterJSON)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to extract subnets")
		subnets = []string{}
	}

	// Determine cluster type
	clusterType, err := determineClusterType(clusterJSON)
	if err != nil {
		return nil, fmt.Errorf("could not determine cluster type: %w", err)
	}

	// Extract cluster infra name
	clusterInfraName, err := extractClusterInfraName(clusterJSON, clusterType)
	if err != nil {
		return nil, fmt.Errorf("could not extract cluster infra name: %w", err)
	}

	// Extract cloud provider
	cloudProvider, err := extractCloudProvider(clusterJSON)
	if err != nil {
		return nil, fmt.Errorf("could not extract cloud provider: %w", err)
	}

	// Extract base domain
	baseDomain := extractBaseDomain(clusterJSON)

	return &Info{
		ID:            internalID,
		InfraName:     clusterInfraName,
		Type:          clusterType,
		CloudProvider: cloudProvider,
		Subnets:       subnets,
		BaseDomain:    baseDomain,
	}, nil
}

func getClusterJSON(clusterID string) (map[string]interface{}, error) {
	cmd := exec.Command("ocm", "describe", "cluster", "--json", clusterID)
	stdout, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to execute ocm command: %w", err)
	}

	log.Debug().Str("output", string(stdout)).Msg("OCM Cluster information")

	var clusterJSON map[string]interface{}
	if err := json.Unmarshal(stdout, &clusterJSON); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	return clusterJSON, nil
}

func extractSubnets(clusterJSON map[string]interface{}) ([]string, error) {
	aws, ok := clusterJSON["aws"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("no AWS configuration found")
	}

	subnetIDs, ok := aws["subnet_ids"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("no subnet IDs configured")
	}

	if len(subnetIDs) == 0 {
		log.Warn().Msg("No subnet ids configured - this will make some checks relying on this useless")
		return []string{}, nil
	}

	subnets := make([]string, len(subnetIDs))
	for i, subnetID := range subnetIDs {
		subnet, ok := subnetID.(string)
		if !ok {
			return nil, fmt.Errorf("subnet ID at index %d is not a string", i)
		}
		subnets[i] = subnet
	}

	return subnets, nil
}

func determineClusterType(clusterJSON map[string]interface{}) (Type, error) {
	log.Debug().Msg("Checking cluster type")

	// Check for Hypershift
	if hypershift, ok := clusterJSON["hypershift"].(map[string]interface{}); ok {
		if enabled, ok := hypershift["enabled"].(bool); ok && enabled {
			log.Debug().Bool("hypershift", enabled).Msg("Checking hypershift")
			return TypeHypershift, nil
		}
	}

	// Check for OSD/ROSA
	if product, ok := clusterJSON["product"].(map[string]interface{}); ok {
		if id, ok := product["id"].(string); ok {
			log.Debug().Str("product", id).Msg("Checking OSD|Rosa")
			switch id {
			case "osd":
				return TypeOSD, nil
			case "rosa":
				return TypeROSA, nil
			}
		}
	}

	return 0, fmt.Errorf("could not determine product - only OSD (on AWS), Rosa and Hypershift are supported")
}

func extractClusterInfraName(clusterJSON map[string]interface{}, clusterType Type) (string, error) {
	switch clusterType {
	case TypeHypershift:
		if id, ok := clusterJSON["id"].(string); ok {
			return id, nil
		}
		return "", fmt.Errorf("could not extract ID for Hypershift cluster")
	default:
		if infraID, ok := clusterJSON["infra_id"].(string); ok {
			return infraID, nil
		}
		return "", fmt.Errorf("did not find a infra id for the cluster")
	}
}

func extractCloudProvider(clusterJSON map[string]interface{}) (string, error) {
	cloudProvider, ok := clusterJSON["cloud_provider"].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("no cloud provider found")
	}

	id, ok := cloudProvider["id"].(string)
	if !ok {
		return "", fmt.Errorf("no cloud provider ID found")
	}

	return id, nil
}

func extractBaseDomain(clusterJSON map[string]interface{}) *string {
	api, ok := clusterJSON["api"].(map[string]interface{})
	if !ok {
		return nil
	}

	url, ok := api["url"].(string)
	if !ok {
		return nil
	}

	// Parse the URL to extract base domain
	// Expected format: https://api.<cluster>.<base-domain>:6443
	parts := strings.Split(url, ":")
	if len(parts) != 3 {
		return nil
	}

	// Remove "https://" and extract the domain part
	domainPart := strings.TrimPrefix(parts[1], "//")
	domainParts := strings.Split(domainPart, ".")
	if len(domainParts) < 3 {
		return nil
	}

	// Join everything after the first two parts (api.<cluster>)
	baseDomain := strings.Join(domainParts[2:], ".")
	log.Debug().Str("base_domain", baseDomain).Msg("Base Domain calculated")

	return &baseDomain
}
