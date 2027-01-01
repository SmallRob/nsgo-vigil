## Summary

What changed, and why?

## How was it tested?

- [ ] `go test ./apps/vigil/...`
- [ ] `go vet ./apps/vigil/...`
- [ ] `cd apps/server && python -m unittest discover -s tests -p "test_*.py" -v`
- [ ] `cd apps/server && python tests/dom_ids_check.py`
- [ ] Manual check (describe platforms / pages)

## Checklist

- [ ] No credentials, private hostnames, internal IP addresses or logs are included
- [ ] User-visible changes have a `changelog.d/<topic>.md` fragment
- [ ] Docs / `ARCHITECTURE.md` updated if behaviour or configuration changed
- [ ] Screenshots attached for UI changes (dark and light themes when relevant)
