// Package sftp registers the "sftp" source type for other modules that load
// FENIX sources through github.com/SanteonNL/fenix/config. Import it for its
// side effect only:
//
//	_ "github.com/SanteonNL/fenix/source/sftp"
package sftp

import _ "github.com/SanteonNL/fenix/internal/source/sftp" // registers the source type in init
