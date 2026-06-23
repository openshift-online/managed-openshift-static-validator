// Package aws implements load balancer resource gathering functionality.
package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing"
	elbv1types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/rs/zerolog/log"
)

// LoadBalancerV2Gatherer gathers modern (ALB/NLB) load balancers
type LoadBalancerV2Gatherer struct {
	Client      *elasticloadbalancingv2.Client
	ClusterInfo *gatherers.Info
}

// Gather implements the Gatherer interface for ELBv2 load balancers
func (lbg *LoadBalancerV2Gatherer) Gather(ctx context.Context) ([]AWSLoadBalancer, error) {
	log.Debug().Msg("Retrieving modern LoadBalancers")

	// Choose collector based on cluster type
	var collector Collector
	switch lbg.ClusterInfo.Type {
	case gatherers.TypeHypershift:
		log.Debug().Msg("Using hypershift collector")
		collector = HypershiftCollector{}
	default:
		log.Debug().Msg("Using default collector")
		collector = DefaultCollector{
			ID:        lbg.ClusterInfo.ID,
			InfraName: lbg.ClusterInfo.InfraName,
		}
	}

	// Get all load balancers
	input := &elasticloadbalancingv2.DescribeLoadBalancersInput{}
	result, err := lbg.Client.DescribeLoadBalancers(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to describe load balancers: %w", err)
	}

	var clusterLBs []AWSLoadBalancer
	lbARNs := make(map[string]elbv2types.LoadBalancer)

	// Build map of load balancers by ARN
	for _, lb := range result.LoadBalancers {
		if lb.LoadBalancerArn != nil {
			lbARNs[*lb.LoadBalancerArn] = lb
		}
	}

	// Check tags for each load balancer
	for arn, lb := range lbARNs {
		log.Debug().Str("arn", arn).Msg("Checking loadbalancer")

		// Get tags for this load balancer
		tagsInput := &elasticloadbalancingv2.DescribeTagsInput{
			ResourceArns: []string{arn},
		}

		tagsResult, err := lbg.Client.DescribeTags(ctx, tagsInput)
		if err != nil {
			return nil, fmt.Errorf("failed to describe tags for load balancer %s: %w", arn, err)
		}

		// Check if any tags match the collector criteria
		var matchingTags []Tag
		for _, tagDescription := range tagsResult.TagDescriptions {
			for _, elbTag := range tagDescription.Tags {
				tag := FromELBv2Tag(elbTag)
				log.Debug().Interface("tag", tag).Msg("Checking tag")

				if collector.MatchTag(tag) {
					log.Debug().Msg("Tag matched")
					// Collect all tags for this load balancer
					for _, t := range tagDescription.Tags {
						matchingTags = append(matchingTags, FromELBv2Tag(t))
					}

					// Add to cluster load balancers
					clusterLBs = append(clusterLBs, AWSLoadBalancer{
						Modern: &ModernLoadBalancer{
							LoadBalancer: lb,
							Tags:         matchingTags,
						},
					})
					break // Found a match, no need to check more tags for this LB
				}
			}
		}
	}

	return clusterLBs, nil
}

// GetClassicLoadBalancers gathers classic (ELB) load balancers
func GetClassicLoadBalancers(ctx context.Context, elbClient *elasticloadbalancing.Client, clusterInfo *gatherers.Info) ([]AWSLoadBalancer, error) {
	log.Debug().Msg("Retrieving classic LoadBalancers")

	// Choose collector based on cluster type
	var collector Collector
	switch clusterInfo.Type {
	case gatherers.TypeHypershift:
		log.Debug().Msg("Using hypershift collector")
		collector = HypershiftCollector{}
	default:
		log.Debug().Msg("Using default collector")
		collector = DefaultCollector{
			ID:        clusterInfo.ID,
			InfraName: clusterInfo.InfraName,
		}
	}

	// Get all classic load balancers
	input := &elasticloadbalancing.DescribeLoadBalancersInput{}
	result, err := elbClient.DescribeLoadBalancers(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to describe classic load balancers: %w", err)
	}

	var clusterLBs []AWSLoadBalancer
	lbNames := make(map[string]elbv1types.LoadBalancerDescription)

	// Build map of load balancers by name
	for _, lb := range result.LoadBalancerDescriptions {
		if lb.LoadBalancerName != nil {
			lbNames[*lb.LoadBalancerName] = lb
		}
	}

	// Check tags for each load balancer
	for lbName, lb := range lbNames {
		log.Debug().Str("name", lbName).Msg("Checking classic loadbalancer")

		// Get tags for this load balancer
		tagsInput := &elasticloadbalancing.DescribeTagsInput{
			LoadBalancerNames: []string{lbName},
		}

		tagsResult, err := elbClient.DescribeTags(ctx, tagsInput)
		if err != nil {
			return nil, fmt.Errorf("failed to describe tags for classic load balancer %s: %w", lbName, err)
		}

		// Check if any tags match the collector criteria
		var matchingTags []Tag
		for _, tagDescription := range tagsResult.TagDescriptions {
			for _, elbTag := range tagDescription.Tags {
				tag := FromELBv1Tag(elbTag)
				log.Debug().Interface("tag", tag).Msg("Checking tag")

				if collector.MatchTag(tag) {
					log.Debug().Msg("Tag matched")
					// Collect all tags for this load balancer
					for _, t := range tagDescription.Tags {
						matchingTags = append(matchingTags, FromELBv1Tag(t))
					}

					// Add to cluster load balancers
					clusterLBs = append(clusterLBs, AWSLoadBalancer{
						Classic: &ClassicLoadBalancer{
							LoadBalancer: lb,
							Tags:         matchingTags,
						},
					})
					break // Found a match, no need to check more tags for this LB
				}
			}
		}
	}

	return clusterLBs, nil
}
