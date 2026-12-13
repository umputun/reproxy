---
worth: maybe
where: app/discovery/provider/file.go:File.Events
added: 2026-12-13
---
# file routes stay out when the config file returns with the same modification time

`File.Events` signals only on a new modification time. If another provider triggers a reload while the
file can't be read, `List` fails and the reload installs no file routes. A file that comes back with the
time it had, a rename away and back for example, never signals again, so its routes stay out until the
file is touched or another provider triggers a reload. The retry the docker and consul providers use does
not carry over as is: retrying on the next successful stat after every failed `List` could keep reloading
all providers while the yaml is invalid, since stat still succeeds. Reproduced while reviewing PR #292.
