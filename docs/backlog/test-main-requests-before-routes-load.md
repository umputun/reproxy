---
worth: yes
where: app/main_test.go:Test_Main
added: 2026-12-27
---
# Test_Main sends requests before the routes are loaded

`Test_Main` waits for `/ping` and then sleeps for one second. Discovery publishes routes one second after
the last provider event, so on a slow run the first request to `/svc1/test` arrives before the routes and
gets a 502. It failed once in a `go test -race` container run while reviewing PR #299, with the request
36 ms ahead of the routes, and passed on the rerun. Raising the interval in `discovery.NewService` in
`app/main.go` from 1s to 1.7s reproduces the same failure.

The fix is to poll `/routes` on the management port until the expected routes are listed, with a deadline,
instead of sleeping. Only the test changes.
