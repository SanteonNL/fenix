// Package sqldb registers the "sqldb" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/sqldb"
package sqldb

import _ "github.com/SanteonNL/fenix/internal/source/sqldb" // registers the source type in init
