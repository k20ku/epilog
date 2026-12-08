package membership

import "github.com/hashicorp/serf/serf"

type SerfEventHandler func(serf.Event)
