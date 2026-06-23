// Package aws implements Route53 DNS resource gathering functionality.
package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/route53"
	route53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers"
	"github.com/rs/zerolog/log"
)

// HostedZoneGatherer gathers Route53 hosted zones for the cluster
type HostedZoneGatherer struct {
	Client      *route53.Client
	ClusterInfo *gatherers.Info
}

// getHostedZones fetches hosted zones that match the cluster's base domain
func (hzg *HostedZoneGatherer) getHostedZones(ctx context.Context) ([]route53types.HostedZone, error) {
	if hzg.ClusterInfo.BaseDomain == nil {
		return nil, fmt.Errorf("base_domain for cluster was empty - could not retrieve HostedZones")
	}

	domain := *hzg.ClusterInfo.BaseDomain
	log.Debug().Str("domain", domain).Msg("Fetching hosted zone for base domain")

	var clusterZones []route53types.HostedZone

	// Use paginator to get all hosted zones
	paginator := route53.NewListHostedZonesPaginator(hzg.Client, &route53.ListHostedZonesInput{})

	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			log.Error().Err(err).Msg("Failed to fetch hosted zones")
			return nil, fmt.Errorf("failed to fetch hosted zones: %w", err)
		}

		for _, zone := range page.HostedZones {
			if zone.Name != nil && strings.Contains(*zone.Name, domain) {
				clusterZones = append(clusterZones, zone)
			}
		}
	}

	return clusterZones, nil
}

// Gather implements the Gatherer interface for hosted zones
func (hzg *HostedZoneGatherer) Gather(ctx context.Context) ([]route53types.HostedZone, error) {
	log.Debug().Msg("Fetching hosted zones")
	return hzg.getHostedZones(ctx)
}

// ResourceRecordGatherer gathers resource record sets for hosted zones
type ResourceRecordGatherer struct {
	Client      *route53.Client
	HostedZones []route53types.HostedZone
}

// getResourceRecords fetches resource records for all provided hosted zones
func (rrg *ResourceRecordGatherer) getResourceRecords(ctx context.Context) ([]HostedZoneWithRecords, error) {
	var hostedZonesWithRecords []HostedZoneWithRecords

	for _, hz := range rrg.HostedZones {
		if hz.Id == nil {
			log.Warn().Interface("hosted_zone", hz).Msg("Hosted zone has no ID, skipping")
			continue
		}

		log.Debug().Str("hosted_zone_id", *hz.Id).Msg("Fetching resource record set for hosted zone")

		input := &route53.ListResourceRecordSetsInput{
			HostedZoneId: hz.Id,
		}

		result, err := rrg.Client.ListResourceRecordSets(ctx, input)
		if err != nil {
			log.Error().Err(err).Str("hosted_zone_id", *hz.Id).Msg("Failed to fetch resource records")
			return nil, fmt.Errorf("failed to fetch resource records for hosted zone %s: %w", *hz.Id, err)
		}

		hzr := HostedZoneWithRecords{
			HostedZone:      hz,
			ResourceRecords: result.ResourceRecordSets,
		}

		hostedZonesWithRecords = append(hostedZonesWithRecords, hzr)
	}

	return hostedZonesWithRecords, nil
}

// Gather implements the Gatherer interface for resource record sets
func (rrg *ResourceRecordGatherer) Gather(ctx context.Context) ([]HostedZoneWithRecords, error) {
	log.Debug().Msg("Fetching resource record sets")
	return rrg.getResourceRecords(ctx)
}
