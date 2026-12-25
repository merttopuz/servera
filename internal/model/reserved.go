package model

import (
	"fmt"
	"regexp"
	"slices"
)

// ownNames are the containers of Servera itself that something dials by name, and those it makes
// beside them. The edge and the agent join every environment's network, where Docker's DNS answers
// for the services too, so a service must not have one of these names (ADR 0117).
var ownNames = []string{
	"servera-agent", "servera-buildkit", "servera-db", "servera-edge", "servera-edge-keep",
	"servera-edge6-look", "servera-former-door", "servera-home-door", "servera-mesh", "servera-mover", "servera-receiver",
	"servera-server", "servera-storage", "servera-tunnel", "servera-upgrader", "servera-voter",
}

// madeName is a name the planner gives a container: what it is for, and the id of what it is of. The
// edge dials these, in every environment.
var madeName = regexp.MustCompile(`^srv-.*[0-9a-f]{32}(-[0-9]+)?$`)

// OwnContainer reports whether name is one of Servera's own containers.
func OwnContainer(name string) bool { return slices.Contains(ownNames, name) }

// ReservedName reports whether a service must not have name on the private network.
func ReservedName(name string) bool {
	return name == "localhost" || OwnContainer(name) || madeName.MatchString(name)
}

// GivesReservedName says which name of Servera's own a change of the settings would give the service.
// One it has already is not refused, so the rest of its settings can still be changed: the planner
// leaves it out.
func (c ServiceConfig) GivesReservedName(next ServiceConfig) error {
	for _, a := range next.Networking.Aliases {
		if ReservedName(a) && !slices.Contains(c.Networking.Aliases, a) {
			return fmt.Errorf("networking.aliases: %q is a name Servera itself uses: choose another", a)
		}
	}
	return nil
}
