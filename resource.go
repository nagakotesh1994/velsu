package velsu

import (
	"slices"
	"strings"
)

// Action holds a typed handler and its registration options. Construct it
// with Route. Configuration methods return a new value and do not register it.
type Action struct {
	register func(Registrar, string, ...HandlerOption)
	opts     []HandlerOption
}

// Route prepares a typed function or controller method for registration.
func Route[Req, Res any](fn HandlerFunc[Req, Res], opts ...HandlerOption) Action {
	if fn == nil {
		panic("velsu: nil route handler")
	}
	return Action{register: func(r Registrar, pattern string, options ...HandlerOption) {
		Handle(r, pattern, fn, options...)
	}, opts: slices.Clone(opts)}
}

func (a Action) with(opt HandlerOption) Action {
	a.opts = append(slices.Clip(a.opts), opt)
	return a
}

// Status sets the successful HTTP status.
func (a Action) Status(code int) Action { return a.with(WithStatus(code)) }

// Summary sets the operation summary.
func (a Action) Summary(s string) Action { return a.with(WithSummary(s)) }

// Tags groups the operation in OpenAPI.
func (a Action) Tags(tags ...string) Action { return a.with(WithTags(tags...)) }

// MCP exposes the action as a tool subject to normal registration checks.
func (a Action) MCP(name, description string) Action { return a.with(WithMCPTool(name, description)) }

// Register installs the configured action with a method and path.
func (a Action) Register(r Registrar, pattern string) {
	if a.register == nil {
		panic("velsu: empty route action")
	}
	a.register(r, pattern, a.opts...)
}

// Resource groups optional controller actions. Only configured actions are exposed.
// Index and Store use the collection path. Show, Update, Patch and Destroy
// use the collection path followed by /{id}.
type Resource struct {
	Index, Store, Show, Update, Patch, Destroy Action
}

// Register installs the selected resource routes on an app or group.
func (res Resource) Register(r Registrar, path string) {
	if !strings.HasPrefix(path, "/") || strings.Trim(path, "/") == "" {
		panic("velsu: expected resource path such as /items")
	}
	path = strings.TrimRight(path, "/")
	item := path + "/{id}"
	for _, route := range []struct {
		pattern string
		action  Action
	}{
		{"GET " + path, res.Index}, {"POST " + path, res.Store},
		{"GET " + item, res.Show}, {"PUT " + item, res.Update},
		{"PATCH " + item, res.Patch}, {"DELETE " + item, res.Destroy},
	} {
		if route.action.register != nil {
			route.action.Register(r, route.pattern)
		}
	}
}
