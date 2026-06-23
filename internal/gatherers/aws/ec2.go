// Package aws implements EC2 resource gathering functionality.
package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/rs/zerolog/log"
)

// ConfiguredSubnetGatherer retrieves subnets for the cluster
// This gatherer will retrieve:
// - All configured subnets
// - All subnets in the same VPC as the configured subnets
// - All subnets tagged for the cluster
type ConfiguredSubnetGatherer struct {
	Client      *ec2.Client
	ClusterInfo *gatherers.Info
}

// getSubnetsConfigured fetches subnets by their IDs from cluster configuration
func (csg *ConfiguredSubnetGatherer) getSubnetsConfigured(ctx context.Context) ([]ec2types.Subnet, error) {
	log.Info().Msg("Fetching subnets via IDs")
	if len(csg.ClusterInfo.Subnets) == 0 {
		return []ec2types.Subnet{}, nil
	}

	input := &ec2.DescribeSubnetsInput{
		SubnetIds: csg.ClusterInfo.Subnets,
	}

	result, err := csg.Client.DescribeSubnets(ctx, input)
	if err != nil {
		log.Error().Err(err).Msg("Failed to fetch configured subnets")
		return nil, fmt.Errorf("failed to fetch configured subnets: %w", err)
	}

	return result.Subnets, nil
}

// getSubnetsByTag fetches subnets by cluster tag
func (csg *ConfiguredSubnetGatherer) getSubnetsByTag(ctx context.Context) ([]ec2types.Subnet, error) {
	clusterNameTag := ClusterTagPrefix + csg.ClusterInfo.InfraName
	log.Info().Str("tag", clusterNameTag).Msg("Fetching subnets via tags")

	input := &ec2.DescribeSubnetsInput{
		Filters: []ec2types.Filter{
			{
				Name:   stringPtr("tag-key"),
				Values: []string{clusterNameTag},
			},
		},
	}

	result, err := csg.Client.DescribeSubnets(ctx, input)
	if err != nil {
		log.Error().Err(err).Msg("Failed to fetch subnets by tags")
		return nil, fmt.Errorf("failed to fetch subnets by tags: %w", err)
	}

	return result.Subnets, nil
}

// getSubnetsByVPC fetches all subnets in a VPC
func (csg *ConfiguredSubnetGatherer) getSubnetsByVPC(ctx context.Context, vpcID string) ([]ec2types.Subnet, error) {
	log.Debug().Str("vpc_id", vpcID).Msg("Retrieving subnets for VPC")

	input := &ec2.DescribeSubnetsInput{
		Filters: []ec2types.Filter{
			{
				Name:   stringPtr("vpc-id"),
				Values: []string{vpcID},
			},
		},
	}

	result, err := csg.Client.DescribeSubnets(ctx, input)
	if err != nil {
		log.Error().Err(err).Str("vpc_id", vpcID).Msg("Failed to fetch subnets by VPC ID")
		return nil, fmt.Errorf("failed to fetch subnets by VPC ID: %w", err)
	}

	return result.Subnets, nil
}

// Gather implements the Gatherer interface for subnets
func (csg *ConfiguredSubnetGatherer) Gather(ctx context.Context) ([]ec2types.Subnet, error) {
	var allSubnets []ec2types.Subnet

	// Get configured subnets
	if configuredSubnets, err := csg.getSubnetsConfigured(ctx); err == nil {
		allSubnets = append(allSubnets, configuredSubnets...)
	}

	// Get subnets by tag
	if taggedSubnets, err := csg.getSubnetsByTag(ctx); err == nil {
		allSubnets = append(allSubnets, taggedSubnets...)
	}

	// If we have some subnets, get all subnets in the same VPC
	if len(allSubnets) > 0 {
		// Extract unique VPC IDs
		vpcIDs := make(map[string]bool)
		for _, subnet := range allSubnets {
			if subnet.VpcId != nil {
				vpcIDs[*subnet.VpcId] = true
			}
		}

		// For simplicity, use the first VPC ID (clusters typically use one VPC)
		for vpcID := range vpcIDs {
			log.Debug().Str("vpc_id", vpcID).Msg("Using VPC ID for subnet discovery")
			if vpcSubnets, err := csg.getSubnetsByVPC(ctx, vpcID); err == nil {
				allSubnets = append(allSubnets, vpcSubnets...)
			}
			break // Use first VPC for now
		}
	}

	// Remove duplicates
	uniqueSubnets := make(map[string]ec2types.Subnet)
	for _, subnet := range allSubnets {
		if subnet.SubnetId != nil {
			uniqueSubnets[*subnet.SubnetId] = subnet
		}
	}

	result := make([]ec2types.Subnet, 0, len(uniqueSubnets))
	for _, subnet := range uniqueSubnets {
		result = append(result, subnet)
	}

	return result, nil
}

// RouteTableGatherer gathers route tables associated with subnets
type RouteTableGatherer struct {
	Client    *ec2.Client
	SubnetIDs []string
}

// Gather implements the Gatherer interface for route tables
func (rtg *RouteTableGatherer) Gather(ctx context.Context) ([]ec2types.RouteTable, error) {
	log.Debug().Strs("subnet_ids", rtg.SubnetIDs).Msg("Retrieving route tables for subnets")

	input := &ec2.DescribeRouteTablesInput{
		Filters: []ec2types.Filter{
			{
				Name:   stringPtr("association.subnet-id"),
				Values: rtg.SubnetIDs,
			},
		},
	}

	result, err := rtg.Client.DescribeRouteTables(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch route tables: %w", err)
	}

	return result.RouteTables, nil
}

// InstanceGatherer gathers EC2 instances and their security groups for the cluster
type InstanceGatherer struct {
	Client      *ec2.Client
	ClusterInfo *gatherers.Info
}

// getSecurityGroups returns the security groups in use by instances of the cluster
func (ig *InstanceGatherer) getSecurityGroups(ctx context.Context, instances []ec2types.Instance) ([]ec2types.SecurityGroup, error) {
	// Collect unique security group IDs
	sgIDs := make(map[string]bool)
	for _, instance := range instances {
		for _, sg := range instance.SecurityGroups {
			if sg.GroupId != nil {
				sgIDs[*sg.GroupId] = true
			}
		}
	}

	if len(sgIDs) == 0 {
		return []ec2types.SecurityGroup{}, nil
	}

	// Convert map keys to slice
	sgIDList := make([]string, 0, len(sgIDs))
	for sgID := range sgIDs {
		sgIDList = append(sgIDList, sgID)
	}

	input := &ec2.DescribeSecurityGroupsInput{
		GroupIds: sgIDList,
	}

	result, err := ig.Client.DescribeSecurityGroups(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch security groups: %w", err)
	}

	return result.SecurityGroups, nil
}

// Gather implements the Gatherer interface for instances
func (ig *InstanceGatherer) Gather(ctx context.Context) ([]AWSInstance, error) {
	clusterTag := fmt.Sprintf("tag:%s%s", ClusterTagPrefix, ig.ClusterInfo.InfraName)

	input := &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{
			{
				Name:   stringPtr(clusterTag),
				Values: []string{"owned"},
			},
		},
	}

	result, err := ig.Client.DescribeInstances(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch instances: %w", err)
	}

	// Flatten instances from reservations
	var allInstances []ec2types.Instance
	for _, reservation := range result.Reservations {
		allInstances = append(allInstances, reservation.Instances...)
	}

	// Get security groups for all instances
	securityGroups, err := ig.getSecurityGroups(ctx, allInstances)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch security groups: %w", err)
	}

	// Create AWSInstance objects with matching security groups
	var awsInstances []AWSInstance
	for _, instance := range allInstances {
		awsInstance := AWSInstance{
			Instance:       instance,
			SecurityGroups: []ec2types.SecurityGroup{},
		}

		// Match security groups to this instance
		for _, sg := range securityGroups {
			for _, instanceSG := range instance.SecurityGroups {
				if instanceSG.GroupId != nil && sg.GroupId != nil &&
					*instanceSG.GroupId == *sg.GroupId {
					awsInstance.SecurityGroups = append(awsInstance.SecurityGroups, sg)
				}
			}
		}

		awsInstances = append(awsInstances, awsInstance)
	}

	return awsInstances, nil
}

// NetworkInterfaceGatherer gathers network interfaces for load balancers
type NetworkInterfaceGatherer struct {
	Client        *ec2.Client
	LoadBalancers []AWSLoadBalancer
}

// Gather implements the Gatherer interface for network interfaces
func (nig *NetworkInterfaceGatherer) Gather(ctx context.Context) ([]ec2types.NetworkInterface, error) {
	log.Debug().Msg("Retrieving ENIs for LoadBalancers")

	// Build descriptions for ENI filtering
	var descriptions []string
	for _, lb := range nig.LoadBalancers {
		if lb.Classic != nil && lb.Classic.LoadBalancer.LoadBalancerName != nil {
			descriptions = append(descriptions, fmt.Sprintf("ELB %s", *lb.Classic.LoadBalancer.LoadBalancerName))
		}
		if lb.Modern != nil && lb.Modern.LoadBalancer.LoadBalancerArn != nil {
			// Extract identifier from ARN for modern load balancers
			arn := *lb.Modern.LoadBalancer.LoadBalancerArn
			parts := strings.Split(arn, "/")
			if len(parts) >= 3 {
				identifier := strings.Join(parts[len(parts)-3:], "/")
				descriptions = append(descriptions, fmt.Sprintf("ELB %s", identifier))
			}
		}
	}

	if len(descriptions) == 0 {
		return []ec2types.NetworkInterface{}, nil
	}

	input := &ec2.DescribeNetworkInterfacesInput{
		Filters: []ec2types.Filter{
			{
				Name:   stringPtr("description"),
				Values: descriptions,
			},
		},
	}

	result, err := nig.Client.DescribeNetworkInterfaces(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch network interfaces: %w", err)
	}

	log.Debug().Interface("network_interfaces", result.NetworkInterfaces).Msg("Found ENIs")
	return result.NetworkInterfaces, nil
}

// Helper function to create string pointers
func stringPtr(s string) *string {
	return &s
}
