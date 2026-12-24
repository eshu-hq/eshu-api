# internal/pgstore/adminmut

PostgreSQL stores backing `eshu-api` admin mutation operations (ported from `eshu/go/internal/storage/postgres` under `#890` Wave 2):

- Collector terminal-failure list, projected list, and acknowledgement store
- Never-claimed workflow item retirement (`WorkflowControlStore.RetireUnclaimedWorkItems`)
- Recovery replay & refinalize store (`RecoveryStore`)
- Repository retirement mark-and-fence (`RetirementStore`, `RetirementFencer`) — S5 `#13242` mark+fence surface only (no reducer purge sweeps)
- Standalone scope retirement mark-and-fence (`ScopeRetirementStore`) — mark+fence surface only (no reducer purge sweeps)
- Delta-union active snapshot reader (`FactStore.ReadDeltaUnionActive`)
- Repository catalog selector matcher (`RepositoryCatalogReader.MatchRepositories`)
- Supply-chain impact holder reopen helper (`ReopenSupplyChainImpactHolderInTransaction`) for Go-evidence fencing
