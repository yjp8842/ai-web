// Package tumblebug holds the CB-Tumblebug types the portal reads and the
// clients that read them (live HTTP and an in-memory fake).
package tumblebug

import (
	"context"
	"errors"
)

// ErrNotFound is returned when Tumblebug reports a missing resource. Tumblebug
// answers some missing nodes with 500 "no Node found"; the live client maps
// that to this error too.
var ErrNotFound = errors.New("tumblebug: not found")

type Readyz struct {
	Message     string `json:"message"`
	Ready       bool   `json:"ready"`
	Initialized bool   `json:"initialized"`
}

type RegionZone struct {
	AssignedRegion string `json:"assignedRegion"`
	AssignedZone   string `json:"assignedZone"`
}

type RegionLocation struct {
	Display string `json:"display"`
}

type RegionDetail struct {
	RegionID   string         `json:"regionId"`
	RegionName string         `json:"regionName"`
	Location   RegionLocation `json:"location"`
}

type ConnConfig struct {
	ConfigName     string        `json:"configName"`
	ProviderName   string        `json:"providerName"`
	RegionZoneInfo RegionZone    `json:"regionZoneInfo"`
	RegionDetail   *RegionDetail `json:"regionDetail"`
	Verified       bool          `json:"verified"`
}

type NodeRegion struct {
	Region string `json:"region"`
	Zone   string `json:"zone"`
}

type NodeImage struct {
	OSType         string `json:"osType"`
	OSDistribution string `json:"osDistribution"`
}

type Node struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	InfraID          string            `json:"infraId"`
	NodeGroupID      string            `json:"nodeGroupId"`
	Description      string            `json:"description"`
	Status           string            `json:"status"`
	TargetStatus     string            `json:"targetStatus"`
	TargetAction     string            `json:"targetAction"`
	CreatedTime      string            `json:"createdTime"`
	PublicIP         string            `json:"publicIP"`
	PrivateIP        string            `json:"privateIP"`
	SSHPort          int               `json:"sshPort"`
	SpecID           string            `json:"specId"`
	ImageID          string            `json:"imageId"`
	CSPSpecName      string            `json:"cspSpecName"`
	ConnectionName   string            `json:"connectionName"`
	Region           NodeRegion        `json:"region"`
	SecurityGroupIDs []string          `json:"securityGroupIds"`
	Label            map[string]string `json:"label"`
	Image            NodeImage         `json:"image"`
	RootDiskSize     any               `json:"rootDiskSize"`
	// SystemMessage is CB-Tumblebug's last message for the node, such as
	// why its creation failed.
	SystemMessage string `json:"systemMessage,omitempty"`
	// Failure is set on a node whose creation failed (status Failed).
	Failure *ProvisioningFailure `json:"failure,omitempty"`
}

// Failure classes of a node creation (model.ProvisioningFailure.Class,
// CB-Tumblebug 0.13.8). Retry logic branches on the class, not the
// CSP-native message (AWS InsufficientInstanceCapacity, GCP STOCKOUT, ...).
const (
	FailureZoneCapacity   = "ZoneCapacity"   // out of stock in that zone; another zone may work
	FailureRegionCapacity = "RegionCapacity" // out of stock across the region
	FailureAccountQuota   = "AccountQuota"   // account limit; every zone hits it
)

// ProvisioningFailure is the classified form of one node-creation failure.
type ProvisioningFailure struct {
	Class          string   `json:"class"`
	Retryable      bool     `json:"retryable"`
	RetryHint      string   `json:"retryHint,omitempty"`
	CSPErrorCode   string   `json:"cspErrorCode,omitempty"`
	AttemptedZone  string   `json:"attemptedZone,omitempty"`
	SuggestedZones []string `json:"suggestedZones,omitempty"`
	Message        string   `json:"message,omitempty"`
}

type Spec struct {
	ID                  string  `json:"id"`
	ProviderName        string  `json:"providerName"`
	RegionName          string  `json:"regionName"`
	CSPSpecName         string  `json:"cspSpecName"`
	VCPU                int     `json:"vCPU"`
	MemoryGiB           float64 `json:"memoryGiB"`
	AcceleratorType     string  `json:"acceleratorType"`
	AcceleratorModel    string  `json:"acceleratorModel"`
	AcceleratorCount    int     `json:"acceleratorCount"`
	AcceleratorMemoryGB float64 `json:"acceleratorMemoryGB"`
	CostPerHour         float64 `json:"costPerHour"`
	AvailabilityStatus  string  `json:"availabilityStatus"`
	// AvailabilityReason says why the status is not Available (quota, stock).
	AvailabilityReason string `json:"availabilityReason,omitempty"`
	// AvailableZones are the zones of the region that offer the spec.
	AvailableZones   []string `json:"availableZones,omitempty"`
	UnavailableZones []string `json:"unavailableZones,omitempty"`
}

// Reader is everything the portal reads from Tumblebug.
type Reader interface {
	Readyz(ctx context.Context) (Readyz, error)
	ConnConfigs(ctx context.Context) ([]ConnConfig, error)
	Nodes(ctx context.Context, ns string) ([]Node, error)
	Spec(ctx context.Context, specID string) (Spec, error)
}
