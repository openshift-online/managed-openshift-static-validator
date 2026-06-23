package checks

import (
	"fmt"
	"strings"

	"github.com/openshift-online/managed-openshift-static-validator/internal"
	"github.com/openshift-online/managed-openshift-static-validator/internal/gatherers/aws"
)

// HostedZoneChecks performs DNS validation checks for a cluster
type HostedZoneChecks struct {
	HostedZones   []aws.HostedZoneWithRecords
	LoadBalancers []aws.AWSLoadBalancer
}

// NewHostedZoneChecks creates a new hosted zone validator
func NewHostedZoneChecks(awsData *aws.AWSClusterData) *HostedZoneChecks {
	return &HostedZoneChecks{
		HostedZones:   awsData.HostedZones,
		LoadBalancers: awsData.LoadBalancers,
	}
}

// getResourceRecordTargets extracts DNS targets from all resource record sets
func (hzc *HostedZoneChecks) getResourceRecordTargets() []ResourceRecordTarget {
	var targets []ResourceRecordTarget

	for _, hostedZone := range hzc.HostedZones {
		for _, recordSet := range hostedZone.ResourceRecords {
			if recordSet.AliasTarget != nil && recordSet.AliasTarget.DNSName != nil {
				target := ResourceRecordTarget{
					Name:   stringValue(recordSet.Name),
					Target: stringValue(recordSet.AliasTarget.DNSName),
				}
				targets = append(targets, target)
			}
		}
	}

	return targets
}

// getLoadBalancerNames extracts DNS names from all load balancers
func (hzc *HostedZoneChecks) getLoadBalancerNames() []string {
	var names []string

	for _, lb := range hzc.LoadBalancers {
		var dnsName string
		if lb.Classic != nil && lb.Classic.LoadBalancer.DNSName != nil {
			dnsName = *lb.Classic.LoadBalancer.DNSName
		} else if lb.Modern != nil && lb.Modern.LoadBalancer.DNSName != nil {
			dnsName = *lb.Modern.LoadBalancer.DNSName
		}

		if dnsName != "" {
			names = append(names, dnsName)
		}
	}

	return names
}

// VerifyNumberOfHostedZones checks that the expected number of hosted zones are present
func (hzc *HostedZoneChecks) VerifyNumberOfHostedZones() internal.Result {
	numZones := len(hzc.HostedZones)

	switch {
	case numZones < 2:
		return internal.Result{
			Message:  fmt.Sprintf("Too few hosted zones found: %d", numZones),
			Severity: internal.SeverityCritical,
		}
	case numZones == 2:
		return internal.Result{
			Message:  "Expected number of hosted zones found: 2",
			Severity: internal.SeverityOK,
		}
	default:
		return internal.Result{
			Message:  fmt.Sprintf("Too many hosted zones found: %d", numZones),
			Severity: internal.SeverityCritical,
		}
	}
}

// VerifyLoadBalancersAreUsed checks that all cluster load balancers are referenced in DNS
func (hzc *HostedZoneChecks) VerifyLoadBalancersAreUsed() []internal.Result {
	var results []internal.Result
	resourceTargets := hzc.getResourceRecordTargets()
	loadBalancerNames := hzc.getLoadBalancerNames()

	for _, lbName := range loadBalancerNames {
		isUsed := false
		var recordName string

		for _, target := range resourceTargets {
			if strings.Contains(target.Target, lbName) {
				isUsed = true
				recordName = target.Name
				break
			}
		}

		if !isUsed {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("LoadBalancer '%s' is not being used in any hosted zone", lbName),
				Severity: internal.SeverityWarning,
			})
		} else {
			results = append(results, internal.Result{
				Message:  fmt.Sprintf("LoadBalancer %s is used in record %s", lbName, recordName),
				Severity: internal.SeverityOK,
			})
		}
	}

	return results
}

// VerifyOnlyKnownLoadBalancersAreUsed checks that DNS records only reference cluster load balancers
func (hzc *HostedZoneChecks) VerifyOnlyKnownLoadBalancersAreUsed() []internal.Result {
	var results []internal.Result
	resourceTargets := hzc.getResourceRecordTargets()
	loadBalancerNames := hzc.getLoadBalancerNames()

	for _, target := range resourceTargets {
		isKnown := false
		for _, lbName := range loadBalancerNames {
			if strings.Contains(target.Target, lbName) {
				isKnown = true
				break
			}
		}

		if !isKnown {
			results = append(results, internal.Result{
				Message: fmt.Sprintf("ResourceRecord '%s' is using a LoadBalancer not associated with the cluster: %s",
					target.Name, target.Target),
				Severity: internal.SeverityWarning,
			})
		}
	}

	return results
}

// Verify implements the Verifier interface
func (hzc *HostedZoneChecks) Verify() []internal.Result {
	var results []internal.Result

	results = append(results, hzc.VerifyNumberOfHostedZones())
	results = append(results, hzc.VerifyLoadBalancersAreUsed()...)
	results = append(results, hzc.VerifyOnlyKnownLoadBalancersAreUsed()...)

	return results
}

// ResourceRecordTarget represents a DNS record target
type ResourceRecordTarget struct {
	Name   string
	Target string
}
