// Package aws provides AWS resource gathering functionality.
package aws

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	route53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/rs/zerolog/log"
)

// AWSClusterData holds all AWS data gathered for a cluster
type AWSClusterData struct {
	Subnets          []ec2types.Subnet           `json:"subnets"`
	RouteTables      []ec2types.RouteTable       `json:"route_tables"`
	LoadBalancers    []AWSLoadBalancer           `json:"load_balancers"`
	LoadBalancerENIs []ec2types.NetworkInterface `json:"load_balancer_enis"`
	Instances        []AWSInstance               `json:"instances"`
	HostedZones      []HostedZoneWithRecords     `json:"hosted_zones"`
}

// AWSClients holds the AWS service clients
type AWSClients struct {
	EC2     *ec2.Client
	ELBv1   *elasticloadbalancing.Client
	ELBv2   *elasticloadbalancingv2.Client
	Route53 *route53.Client
}

// determineProxy returns proxy configuration if HTTPS_PROXY env var is set
func determineProxy() (aws.HTTPClient, error) {
	proxyURL := os.Getenv("HTTPS_PROXY")
	if proxyURL == "" {
		proxyURL = os.Getenv("https_proxy")
	}
	if proxyURL == "" {
		return nil, nil
	}

	parsedURL, err := url.Parse(proxyURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse proxy URL: %w", err)
	}

	if parsedURL.Scheme == "" {
		log.Error().Msg("Configured proxy did not specify a scheme - falling back to HTTP")
		proxyURL = "http://" + proxyURL
		parsedURL, err = url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("failed to parse corrected proxy URL: %w", err)
		}
	}

	// For now, return nil as proxy support requires additional HTTP client implementation
	// This can be implemented later if needed
	log.Debug().Str("proxy", proxyURL).Msg("Proxy configuration detected but not implemented")
	return nil, nil
}

// NewAWSClients creates AWS service clients with optional proxy support
func NewAWSClients(ctx context.Context) (*AWSClients, error) {
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"), // Default region, will be overridden by profile/env
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	log.Debug().Str("region", cfg.Region).Msg("Using AWS region")

	// Check for proxy configuration
	if proxyClient, err := determineProxy(); err != nil {
		log.Warn().Err(err).Msg("Failed to configure proxy")
	} else if proxyClient != nil {
		log.Debug().Msg("Using proxy")
		// TODO: Implement proxy client configuration
		// cfg.HTTPClient = proxyClient
	} else {
		log.Debug().Msg("Not using a proxy")
	}

	return &AWSClients{
		EC2:     ec2.NewFromConfig(cfg),
		ELBv1:   elasticloadbalancing.NewFromConfig(cfg),
		ELBv2:   elasticloadbalancingv2.NewFromConfig(cfg),
		Route53: route53.NewFromConfig(cfg),
	}, nil
}

// Gather collects all required AWS data for the cluster concurrently
func Gather(ctx context.Context, clusterInfo *gatherers.Info) (*AWSClusterData, error) {
	clients, err := NewAWSClients(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create AWS clients: %w", err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	errors := make([]error, 0)

	// Results
	var (
		subnets          []ec2types.Subnet
		routeTables      []ec2types.RouteTable
		loadBalancers    []AWSLoadBalancer
		loadBalancerENIs []ec2types.NetworkInterface
		instances        []AWSInstance
		hostedZones      []HostedZoneWithRecords
	)

	// Gather load balancer data
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Info().Msg("Fetching LoadBalancer data")

		// Get ELBv2 load balancers
		elbv2Gatherer := &LoadBalancerV2Gatherer{
			Client:      clients.ELBv2,
			ClusterInfo: clusterInfo,
		}
		modernLBs, err := elbv2Gatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather ELBv2 load balancers: %w", err))
			mu.Unlock()
			return
		}

		// Get classic load balancers
		classicLBs, err := GetClassicLoadBalancers(ctx, clients.ELBv1, clusterInfo)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather classic load balancers: %w", err))
			mu.Unlock()
			return
		}

		// Combine all load balancers
		allLBs := make([]AWSLoadBalancer, 0, len(modernLBs)+len(classicLBs))
		allLBs = append(allLBs, modernLBs...)
		allLBs = append(allLBs, classicLBs...)

		// Get ENIs for load balancers
		eniGatherer := &NetworkInterfaceGatherer{
			Client:        clients.EC2,
			LoadBalancers: allLBs,
		}
		enis, err := eniGatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather ENIs: %w", err))
			mu.Unlock()
			return
		}

		mu.Lock()
		loadBalancers = allLBs
		loadBalancerENIs = enis
		mu.Unlock()
	}()

	// Gather subnet and route table data
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Info().Msg("Fetching Subnet data")

		// Get configured subnets
		subnetGatherer := &ConfiguredSubnetGatherer{
			Client:      clients.EC2,
			ClusterInfo: clusterInfo,
		}
		gatheredSubnets, err := subnetGatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather subnets: %w", err))
			mu.Unlock()
			return
		}

		// Extract subnet IDs for route table gathering
		subnetIDs := make([]string, 0, len(gatheredSubnets))
		for _, subnet := range gatheredSubnets {
			if subnet.SubnetId != nil {
				subnetIDs = append(subnetIDs, *subnet.SubnetId)
			}
		}

		log.Info().Msg("Fetching all routetables")
		routeTableGatherer := &RouteTableGatherer{
			Client:    clients.EC2,
			SubnetIDs: subnetIDs,
		}
		gatheredRouteTables, err := routeTableGatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather route tables: %w", err))
			mu.Unlock()
			return
		}

		mu.Lock()
		subnets = gatheredSubnets
		routeTables = gatheredRouteTables
		mu.Unlock()
	}()

	// Gather instance data
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Info().Msg("Fetching instances and security groups")

		instanceGatherer := &InstanceGatherer{
			Client:      clients.EC2,
			ClusterInfo: clusterInfo,
		}
		gatheredInstances, err := instanceGatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather instances: %w", err))
			mu.Unlock()
			return
		}

		mu.Lock()
		instances = gatheredInstances
		mu.Unlock()
	}()

	// Gather hosted zone data
	wg.Add(1)
	go func() {
		defer wg.Done()
		log.Info().Msg("Fetching hostedzones")

		hostedZoneGatherer := &HostedZoneGatherer{
			Client:      clients.Route53,
			ClusterInfo: clusterInfo,
		}
		zones, err := hostedZoneGatherer.Gather(ctx)
		if err != nil {
			log.Warn().Err(err).Msg("Failed to gather hosted zones, continuing without them")
			zones = []route53types.HostedZone{}
		}

		resourceRecordGatherer := &ResourceRecordGatherer{
			Client:      clients.Route53,
			HostedZones: zones,
		}
		gatheredHostedZones, err := resourceRecordGatherer.Gather(ctx)
		if err != nil {
			mu.Lock()
			errors = append(errors, fmt.Errorf("failed to gather resource records: %w", err))
			mu.Unlock()
			return
		}

		mu.Lock()
		hostedZones = gatheredHostedZones
		mu.Unlock()
	}()

	wg.Wait()

	// Check for errors
	if len(errors) > 0 {
		return nil, fmt.Errorf("failed to gather AWS data: %v", errors)
	}

	return &AWSClusterData{
		Subnets:          subnets,
		RouteTables:      routeTables,
		LoadBalancers:    loadBalancers,
		LoadBalancerENIs: loadBalancerENIs,
		Instances:        instances,
		HostedZones:      hostedZones,
	}, nil
}
