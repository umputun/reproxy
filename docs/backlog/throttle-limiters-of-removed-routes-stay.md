---
worth: maybe
where: app/proxy/handlers.go:limiterUserHandler
added: 2026-12-27
---
# throttle limiters of removed routes stay in memory

`routeLimiters` keeps one limiter for each server, source and rate, and nothing removes it when the route goes
away. Expired client entries are replaced only when a new client arrives in the same limiter, so a removed route
keeps its last clients until a restart. Docker containers that come and go under new names with `reproxy.throttle`
set add up this way. A client can't cause it, and it needs many route changes to matter.

A fix has to drop the limiters of routes missing after a discovery reload and keep the ones of unchanged routes,
so the handler needs to learn about reloads. Found by the revmux rounds on PR #301.
