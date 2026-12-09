// Package all registers every built-in adapter type.
package all

import (
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/alertmanager"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/jaeger"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/loki"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/opensearch"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/prometheus"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/signalyard"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/tempo"
)
