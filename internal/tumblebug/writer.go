package tumblebug

import "context"

// NodeGroupReq adds a node group to an existing infra
// (model.AddNodeGroupDynamicReq). Name becomes the node group name and the
// nodes are named name-1, name-2, ...
type NodeGroupReq struct {
	Name          string            `json:"name"`
	SpecID        string            `json:"specId"`
	ImageID       string            `json:"imageId"`
	NodeGroupSize int               `json:"nodeGroupSize,omitempty"`
	RootDiskSize  int               `json:"rootDiskSize,omitempty"`
	Description   string            `json:"description,omitempty"`
	Label         map[string]string `json:"label,omitempty"`
	// Zone pins the node to one zone of the spec's region. Empty lets
	// CB-Tumblebug pick a zone that offers the spec.
	Zone string `json:"zone,omitempty"`
}

// NodeGroupReview is the answer of nodeGroupDynamicReview, the fields the
// portal uses.
type NodeGroupReview struct {
	CanCreate     bool     `json:"canCreate"`
	Status        string   `json:"status"`
	Message       string   `json:"message"`
	Errors        []string `json:"errors"`
	Warnings      []string `json:"warnings"`
	EstimatedCost string   `json:"estimatedCost"`
}

// Writer is what the live executor changes on the infra side, through AI-API.
type Writer interface {
	Node(ctx context.Context, ns, infra, node string) (Node, error)
	ReviewNodeGroup(ctx context.Context, ns, infra string, r NodeGroupReq) (NodeGroupReview, error)
	AddNodeGroup(ctx context.Context, ns, infra string, r NodeGroupReq) error
	ControlNode(ctx context.Context, ns, infra, node, action string) error
	// DeleteNode removes the node record after terminate.
	DeleteNode(ctx context.Context, ns, infra, node string) error
	// DeleteFailedNode removes the record of a node whose creation failed
	// (AI-API refuses it for any node not in Failed).
	DeleteFailedNode(ctx context.Context, ns, infra, node string) error
	// DeleteNodeGroupSecurityGroup removes the security group of a node
	// group with no node left ({infra}-{group}), which outlives its nodes.
	DeleteNodeGroupSecurityGroup(ctx context.Context, ns, infra, group string) error
}
