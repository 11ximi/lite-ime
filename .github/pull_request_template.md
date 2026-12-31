## Summary
-

## Verification
- [ ] `make check`
- [ ] `CGO_ENABLED=1 go test -race -count=1 ./...`
- [ ] Changes stay scoped to a single feature/fix without unrelated refactors
- [ ] Input-method changes verified against existing gate/baseline (`make gate`)
- [ ] Real-device-only behavior not covered by headless tests is listed below

## Platform / manual notes
-
