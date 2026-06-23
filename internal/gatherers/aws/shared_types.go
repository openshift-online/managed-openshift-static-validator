// Package aws contains shared types and utilities for AWS resource gathering.
package aws

import (
	"strings"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elbv1types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	route53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/rs/zerolog/log"
)

// Tag constants for resource filtering
const (
	DefaultRouterTagHypershift   = "kubernetes.io/service-name"
	DefaultRouterValueHypershift = "openshift-ingress/router-default"
	DefaultRouterTag             = "openshift-ingress/router-default"
	ClusterTagPrefix             = "kubernetes.io/cluster/"
)

// Tag represents a unified tag structure across different AWS services
type Tag struct {
	Key   *string `json:"key,omitempty"`
	Value *string `json:"value,omitempty"`
}

// FromELBv1Tag converts ELBv1 tag to unified tag
func FromELBv1Tag(tag elbv1types.Tag) Tag {
	return Tag{
		Key:   tag.Key,
		Value: tag.Value,
	}
}

// FromELBv2Tag converts ELBv2 tag to unified tag
func FromELBv2Tag(tag elbv2types.Tag) Tag {
	return Tag{
		Key:   tag.Key,
		Value: tag.Value,
	}
}

// AWSLoadBalancer abstracts over classic and modern load balancers
type AWSLoadBalancer struct {
	Classic *ClassicLoadBalancer `json:"classic,omitempty"`
	Modern  *ModernLoadBalancer  `json:"modern,omitempty"`
}

// ClassicLoadBalancer wraps ELBv1 load balancer with tags
type ClassicLoadBalancer struct {
	LoadBalancer elbv1types.LoadBalancerDescription `json:"load_balancer"`
	Tags         []Tag                              `json:"tags"`
}

// ModernLoadBalancer wraps ELBv2 load balancer with tags
type ModernLoadBalancer struct {
	LoadBalancer elbv2types.LoadBalancer `json:"load_balancer"`
	Tags         []Tag                   `json:"tags"`
}

// GetName returns the load balancer name
func (alb AWSLoadBalancer) GetName() string {
	if alb.Classic != nil && alb.Classic.LoadBalancer.LoadBalancerName != nil {
		return *alb.Classic.LoadBalancer.LoadBalancerName
	}
	if alb.Modern != nil && alb.Modern.LoadBalancer.LoadBalancerName != nil {
		return *alb.Modern.LoadBalancer.LoadBalancerName
	}
	return ""
}

// GetTags returns the tags for the load balancer
func (alb AWSLoadBalancer) GetTags() []Tag {
	if alb.Classic != nil {
		return alb.Classic.Tags
	}
	if alb.Modern != nil {
		return alb.Modern.Tags
	}
	return []Tag{}
}

// Collector interface for resource filtering based on tags
type Collector interface {
	MatchTag(tag Tag) bool
}

// HypershiftCollector filters resources for Hypershift clusters
type HypershiftCollector struct{}

// MatchTag checks if a tag matches Hypershift router criteria
func (hc HypershiftCollector) MatchTag(tag Tag) bool {
	log.Debug().
		Interface("tag", tag).
		Str("expected_key", DefaultRouterTagHypershift).
		Str("expected_value", DefaultRouterValueHypershift).
		Msg("Checking if tag matches Hypershift criteria")

	return tag.Key != nil && *tag.Key == DefaultRouterTagHypershift &&
		tag.Value != nil && *tag.Value == DefaultRouterValueHypershift
}

// DefaultCollector filters resources for OSD/ROSA clusters
type DefaultCollector struct {
	ID        string
	InfraName string
}

// MatchTag checks if a tag matches OSD/ROSA cluster criteria
func (dc DefaultCollector) MatchTag(tag Tag) bool {
	clusterIDTag := ClusterTagPrefix + dc.ID
	clusterNameTag := ClusterTagPrefix + dc.InfraName

	log.Debug().
		Interface("tag", tag).
		Str("cluster_id_tag", clusterIDTag).
		Str("cluster_name_tag", clusterNameTag).
		Msg("Checking if tag matches default cluster criteria")

	if tag.Key == nil || tag.Value == nil {
		return false
	}

	keyMatches := strings.Contains(*tag.Key, clusterIDTag) || strings.Contains(*tag.Key, clusterNameTag)
	valueMatches := *tag.Value == "owned" || *tag.Value == "shared"

	return keyMatches && valueMatches
}

// AWSInstance wraps EC2 instance with its security groups
type AWSInstance struct {
	Instance       ec2types.Instance        `json:"instance"`
	SecurityGroups []ec2types.SecurityGroup `json:"security_groups"`
}

// HostedZoneWithRecords wraps Route53 hosted zone with its resource records
type HostedZoneWithRecords struct {
	HostedZone      route53types.HostedZone          `json:"hosted_zone"`
	ResourceRecords []route53types.ResourceRecordSet `json:"resource_records"`
}
