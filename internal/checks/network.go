package checks

import (
	"fmt"
	"strings"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/openshift-online/managed-openshift-static-validator/internal"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers/aws"
	"github.com/rs/zerolog/log"
)

const (
	PrivateELBTag = "kubernetes.io/role/internal-elb"
	PublicELBTag  = "kubernetes.io/role/elb"
	ClusterTag    = "kubernetes.io/cluster/"
)

// ClusterNetwork performs network validation checks for a cluster
type ClusterNetwork struct {
	ClusterInfo             *gatherers.Info
	AllSubnets              []ec2types.Subnet
	RouteTables             []ec2types.RouteTable
	SubnetRouteTableMapping map[string]ec2types.RouteTable
	LoadBalancers           []aws.AWSLoadBalancer
	LoadBalancerENIs        []ec2types.NetworkInterface
}

// NewClusterNetwork creates a new cluster network validator
func NewClusterNetwork(clusterInfo *gatherers.Info, awsData *aws.AWSClusterData) *ClusterNetwork {
	cn := &ClusterNetwork{
		ClusterInfo:      clusterInfo,
		AllSubnets:       awsData.Subnets,
		RouteTables:      awsData.RouteTables,
		LoadBalancers:    awsData.LoadBalancers,
		LoadBalancerENIs: awsData.LoadBalancerENIs,
	}
	cn.SubnetRouteTableMapping = cn.deriveSubnetRouteTableMapping()
	return cn
}

// deriveSubnetRouteTableMapping creates a mapping of subnet IDs to their route tables
func (cn *ClusterNetwork) deriveSubnetRouteTableMapping() map[string]ec2types.RouteTable {
	mapping := make(map[string]ec2types.RouteTable)

	for _, subnet := range cn.AllSubnets {
		if subnet.SubnetId == nil {
			continue
		}
		subnetID := *subnet.SubnetId

		// Find the route table associated with this subnet
		for _, rtb := range cn.RouteTables {
			for _, association := range rtb.Associations {
				if association.SubnetId != nil && *association.SubnetId == subnetID {
					mapping[subnetID] = rtb
					break
				}
			}
		}
	}

	return mapping
}

// configuredSubnets returns the subnets configured for the cluster
func (cn *ClusterNetwork) configuredSubnets() []ec2types.Subnet {
	if len(cn.ClusterInfo.Subnets) == 0 {
		return cn.AllSubnets
	}

	var configured []ec2types.Subnet
	for _, subnet := range cn.AllSubnets {
		if subnet.SubnetId == nil {
			continue
		}

		for _, configuredID := range cn.ClusterInfo.Subnets {
			if *subnet.SubnetId == configuredID {
				configured = append(configured, subnet)
				break
			}
		}
	}

	return configured
}

// getPublicSubnets returns subnet IDs that are connected to an internet gateway
func (cn *ClusterNetwork) getPublicSubnets() []string {
	var publicSubnets []string

	for subnetID, rtb := range cn.SubnetRouteTableMapping {
		for _, route := range rtb.Routes {
			if route.DestinationCidrBlock != nil && *route.DestinationCidrBlock == "0.0.0.0/0" {
				if route.GatewayId != nil && strings.HasPrefix(*route.GatewayId, "igw-") {
					publicSubnets = append(publicSubnets, subnetID)
					break
				}
			}
		}
	}

	return publicSubnets
}

// getPrivateSubnets returns subnet IDs that are NOT connected to an internet gateway
func (cn *ClusterNetwork) getPrivateSubnets() []string {
	var privateSubnets []string

	for subnetID, rtb := range cn.SubnetRouteTableMapping {
		hasDefaultRoute := false
		hasNATRoute := false

		for _, route := range rtb.Routes {
			if route.DestinationCidrBlock != nil && *route.DestinationCidrBlock == "0.0.0.0/0" {
				hasDefaultRoute = true
				if route.NatGatewayId != nil {
					hasNATRoute = true
				}
				break
			}
		}

		// Private subnets either have no default route or route through NAT gateway
		if !hasDefaultRoute || hasNATRoute {
			privateSubnets = append(privateSubnets, subnetID)
		}
	}

	return privateSubnets
}

// VerifyNumberOfSubnets checks that AZs have the expected number of subnets (≤2 per AZ)
func (cn *ClusterNetwork) VerifyNumberOfSubnets() internal.Result {
	log.Info().Msg("Checking number of subnets per AZ")

	subnetsPerAZ := make(map[string]map[string]int)
	var problematicAZs []string

	for _, subnet := range cn.AllSubnets {
		if subnet.AvailabilityZone == nil || subnet.VpcId == nil {
			continue
		}

		az := *subnet.AvailabilityZone
		vpcID := *subnet.VpcId

		if subnetsPerAZ[vpcID] == nil {
			subnetsPerAZ[vpcID] = make(map[string]int)
		}

		log.Info().
			Str("subnet_id", stringValue(subnet.SubnetId)).
			Str("az", az).
			Msg("Checking subnet in AZ")

		subnetsPerAZ[vpcID][az]++

		if subnetsPerAZ[vpcID][az] > 2 {
			azKey := fmt.Sprintf("%s (AZ: %s)", vpcID, az)
			if !contains(problematicAZs, azKey) {
				problematicAZs = append(problematicAZs, azKey)
			}
		}
	}

	if len(problematicAZs) == 0 {
		return internal.Result{
			Message:  "AZs have the expected number of subnets",
			Severity: internal.SeverityOK,
		}
	}

	return internal.Result{
		Message:  fmt.Sprintf("There are too many subnets in the following VPC: %s", strings.Join(problematicAZs, ", ")),
		Severity: internal.SeverityWarning,
	}
}

// VerifySubnetTags checks that subnets are tagged correctly for the cluster and ELB usage
func (cn *ClusterNetwork) VerifySubnetTags() []internal.Result {
	log.Info().Msg("Checking tags per subnet")

	var results []internal.Result
	publicSubnets := cn.getPublicSubnets()
	privateSubnets := cn.getPrivateSubnets()

	for _, subnet := range cn.AllSubnets {
		if subnet.SubnetId == nil {
			continue
		}

		subnetID := *subnet.SubnetId
		log.Debug().Str("subnet_id", subnetID).Msg("Checking subnet")

		var (
			clusterTagNotShared  = false
			missingClusterTag    = false
			incorrectClusterTag  string
			missingPrivateELBTag = true
			missingPublicELBTag  = true
		)

		// Determine tag name based on cluster type
		var tagName string
		switch cn.ClusterInfo.Type {
		case gatherers.TypeOSD, gatherers.TypeROSA:
			tagName = cn.ClusterInfo.InfraName
		case gatherers.TypeHypershift:
			tagName = cn.ClusterInfo.ID
		}

		// Find ownership tags
		var ownershipTags []ec2types.Tag
		for _, tag := range subnet.Tags {
			if tag.Key != nil && strings.Contains(*tag.Key, ClusterTag) {
				ownershipTags = append(ownershipTags, tag)
			}
		}

		// Analyze ownership tags
		switch len(ownershipTags) {
		case 0:
			missingClusterTag = true
		case 1:
			tag := ownershipTags[0]
			if tag.Key != nil && !strings.Contains(*tag.Key, tagName) {
				incorrectClusterTag = *tag.Key
			}
		default:
			var thisClusterTags []ec2types.Tag
			for _, tag := range ownershipTags {
				if tag.Key != nil && strings.Contains(*tag.Key, tagName) {
					thisClusterTags = append(thisClusterTags, tag)
				}
			}
			if len(thisClusterTags) == 0 {
				missingClusterTag = true
			} else if thisClusterTags[0].Value != nil && *thisClusterTags[0].Value != "shared" {
				clusterTagNotShared = true
			}
		}

		// Check ELB tags based on subnet type
		isPublic := contains(publicSubnets, subnetID)
		isPrivate := contains(privateSubnets, subnetID)

		if !isPrivate {
			missingPrivateELBTag = false
		}
		if !isPublic {
			missingPublicELBTag = false
		}

		for _, tag := range subnet.Tags {
			if tag.Key == nil {
				continue
			}

			if isPrivate && strings.Contains(*tag.Key, PrivateELBTag) {
				missingPrivateELBTag = false
			}
			if isPublic && strings.Contains(*tag.Key, PublicELBTag) {
				missingPublicELBTag = false
			}
		}

		// Generate verification results
		if missingClusterTag {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is missing cluster tag: %s%s", subnetID, ClusterTag, cn.ClusterInfo.InfraName),
				Severity: internal.SeverityInfo,
			})
		}

		if incorrectClusterTag != "" {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is using incorrect cluster tag: %s", subnetID, incorrectClusterTag),
				Severity: internal.SeverityCritical,
			})
		}

		if clusterTagNotShared {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is using multiple cluster tags, but this cluster's tag is not set to shared", subnetID),
				Severity: internal.SeverityCritical,
			})
		}

		if missingPrivateELBTag {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is missing private ELB tag", subnetID),
				Severity: internal.SeverityInfo,
			})
		}

		if missingPublicELBTag {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is missing public ELB tag", subnetID),
				Severity: internal.SeverityInfo,
			})
		}

		if !missingClusterTag && incorrectClusterTag == "" && !clusterTagNotShared &&
			!missingPrivateELBTag && !missingPublicELBTag {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Subnet %s is correctly setup: expected tags are present.", subnetID),
				Severity: internal.SeverityOK,
			})
		}
	}

	return results
}

// VerifySubnetRouteTables checks subnet route table configuration (only for non-BYOVPC)
func (cn *ClusterNetwork) VerifySubnetRouteTables() []internal.Result {
	if len(cn.ClusterInfo.Subnets) > 0 {
		return []internal.Result{
			{
				Message:  "The cluster is BYOVPC - will not check routetables for subnets",
				Severity: internal.SeverityOK,
			},
		}
	}
	return []internal.Result{}
}

// VerifyNumberOfLoadBalancersForServices checks for multiple load balancers per service
func (cn *ClusterNetwork) VerifyNumberOfLoadBalancersForServices() []internal.Result {
	var results []internal.Result
	serviceLBs := make(map[string][]*aws.AWSLoadBalancer)

	for i := range cn.LoadBalancers {
		lb := &cn.LoadBalancers[i]

		var tags []aws.Tag
		if lb.Classic != nil {
			tags = lb.Classic.Tags
		} else if lb.Modern != nil {
			tags = lb.Modern.Tags
		}

		for _, tag := range tags {
			if tag.Key != nil && *tag.Key == aws.DefaultRouterTag {
				serviceLBs[*tag.Key] = append(serviceLBs[*tag.Key], lb)
			}
		}
	}

	for service, lbs := range serviceLBs {
		if len(lbs) > 1 {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("Service %s has multiple Load Balancers (%d) associated", service, len(lbs)),
				Severity: internal.SeverityWarning,
			})
		}
	}

	return results
}

// VerifyLoadBalancerSubnets checks that load balancers use configured subnets
func (cn *ClusterNetwork) VerifyLoadBalancerSubnets() []internal.Result {
	var results []internal.Result
	configuredSubnets := cn.configuredSubnets()
	configuredSubnetIDs := make(map[string]bool)

	for _, subnet := range configuredSubnets {
		if subnet.SubnetId != nil {
			configuredSubnetIDs[*subnet.SubnetId] = true
		}
	}

	log.Debug().Interface("configured_subnets", configuredSubnetIDs).Msg("Configured subnets")

	for _, lb := range cn.LoadBalancers {
		// Currently only check modern load balancers (ALB/NLB)
		if lb.Modern == nil {
			continue
		}

		modernLB := lb.Modern.LoadBalancer
		for _, az := range modernLB.AvailabilityZones {
			if az.SubnetId != nil {
				subnetID := *az.SubnetId
				if !configuredSubnetIDs[subnetID] {
					results = append(results, internal.Result{
						Message: fmt.Sprintf("LoadBalancer %s is using subnet %s (AZ: %s) that is not configured for this cluster.",
							stringValue(modernLB.LoadBalancerArn),
							subnetID,
							stringValue(az.ZoneName)),
						Severity: internal.SeverityWarning,
					})
				}
			}
		}
	}

	if len(results) == 0 {
		results = append(results, internal.Result{
			Message:  "LoadBalancer subnet associations are correct",
			Severity: internal.SeverityOK,
		})
	}

	return results
}

// VerifyLoadBalancerENISubnets checks that load balancer ENIs use configured subnets
func (cn *ClusterNetwork) VerifyLoadBalancerENISubnets() []internal.Result {
	if len(cn.LoadBalancerENIs) == 0 {
		return []internal.Result{
			{
				Message:  "No ENIs found",
				Severity: internal.SeverityCritical,
			},
		}
	}

	var results []internal.Result
	configuredSubnets := cn.configuredSubnets()
	configuredSubnetIDs := make(map[string]bool)

	for _, subnet := range configuredSubnets {
		if subnet.SubnetId != nil {
			configuredSubnetIDs[*subnet.SubnetId] = true
		}
	}

	for _, eni := range cn.LoadBalancerENIs {
		if eni.SubnetId != nil {
			subnetID := *eni.SubnetId
			if !configuredSubnetIDs[subnetID] {
				results = append(results, internal.Result{
					Message: fmt.Sprintf("LoadBalancer ENI %s is using a non-cluster subnet: %s",
						stringValue(eni.NetworkInterfaceId), subnetID),
					Severity: internal.SeverityWarning,
				})
			} else {
				results = append(results, internal.Result{
					Message: fmt.Sprintf("LoadBalancer ENI %s is using cluster subnet: %s",
						stringValue(eni.NetworkInterfaceId), subnetID),
					Severity: internal.SeverityOK,
				})
			}
		}
	}

	return results
}

// Verify implements the Verifier interface
func (cn *ClusterNetwork) Verify() []internal.Result {
	var results []internal.Result

	results = append(results, cn.VerifyNumberOfSubnets())
	results = append(results, cn.VerifyLoadBalancerSubnets()...)
	results = append(results, cn.VerifySubnetTags()...)
	results = append(results, cn.VerifyLoadBalancerENISubnets()...)
	results = append(results, cn.VerifyNumberOfLoadBalancersForServices()...)

	return results
}

// Helper functions
func stringValue(s *string) string {
	if s != nil {
		return *s
	}
	return ""
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
