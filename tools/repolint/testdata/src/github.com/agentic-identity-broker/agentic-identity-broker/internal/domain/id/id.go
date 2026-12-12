// Package id is a stub of internal/domain/id for the repolint fixtures.
package id

import "github.com/google/uuid"

type AgentID uuid.UUID

func NewAgentID() AgentID                    { return AgentID(uuid.New()) }
func ParseAgentID(s string) (AgentID, error) { u, err := uuid.Parse(s); return AgentID(u), err }
func MustParseAgentID(s string) AgentID      { return AgentID(uuid.MustParse(s)) }
func (id AgentID) String() string            { return uuid.UUID(id).String() }
func (id AgentID) IsZero() bool              { return uuid.UUID(id) == uuid.Nil }
func (id *AgentID) Scan(src any) error       { _ = (*uuid.UUID)(id); return nil }

type ServiceID uuid.UUID

func ParseServiceID(s string) (ServiceID, error) { u, err := uuid.Parse(s); return ServiceID(u), err }
func MustParseServiceID(s string) ServiceID      { return ServiceID(uuid.MustParse(s)) }
func (id ServiceID) String() string              { return uuid.UUID(id).String() }

type ClientID string

func NewClientID(s string) ClientID { return ClientID(s) }
func (id ClientID) String() string  { return string(id) }

type Principal string

func NewPrincipal(s string) Principal { return Principal(s) }

// MustParse is not a MustParseXxxID function.
func MustParse(s string) AgentID { return AgentID(uuid.MustParse(s)) }
