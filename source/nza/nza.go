// Package nza registers the "nza" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/nza"
package nza

import _ "github.com/SanteonNL/fenix/internal/source/nza" // registers the source type in init
