package velsu

import "net/http"

// Get registers a typed GET handler on an app or group.
// Pass a path without the method. Use [Empty] for a request without a body.
// Options and defaults are the same as [Handle].
func Get[Req, Res any](r Registrar, path string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	Handle(r, http.MethodGet+" "+path, fn, opts...)
}

// Post registers a typed POST handler on an app or group.
// Pass a path without the method. The handler determines the JSON request and response types.
// Options and defaults are the same as [Handle].
func Post[Req, Res any](r Registrar, path string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	Handle(r, http.MethodPost+" "+path, fn, opts...)
}

// Put registers a typed PUT handler on an app or group.
// Pass a path without the method. The handler determines the JSON request and response types.
// Options and defaults are the same as [Handle].
func Put[Req, Res any](r Registrar, path string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	Handle(r, http.MethodPut+" "+path, fn, opts...)
}

// Patch registers a typed PATCH handler on an app or group.
// Pass a path without the method. The handler determines the JSON request and response types.
// Options and defaults are the same as [Handle].
func Patch[Req, Res any](r Registrar, path string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	Handle(r, http.MethodPatch+" "+path, fn, opts...)
}

// Delete registers a typed DELETE handler on an app or group.
// Pass a path without the method. Use [Empty] for a request without a body.
// Options and defaults are the same as [Handle].
func Delete[Req, Res any](r Registrar, path string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	Handle(r, http.MethodDelete+" "+path, fn, opts...)
}
