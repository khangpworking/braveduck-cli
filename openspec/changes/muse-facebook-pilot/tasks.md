## 1. Local checks

- [x] 1.1 Isolate the tool, require a dedicated key and refuse live delivery.
- [x] 1.2 Test schema discovery, a synthetic batch, empty and incomplete scans and malformed inputs.
- [x] 1.3 Check access isolation, key revocation and two unchanged test boards.
- [x] 1.4 Run local Go tests, race tests and vet for the changed packages.

## 2. Owner decisions and pilot

- [ ] 2.1 Owner reviews the proposed rule and approves a dry-run deployment.
- [ ] 2.2 Deploy the pilot, verify the public challenge and provision a dedicated key securely.
- [ ] 2.3 Verify discovery and synthetic delivery from Muse. Keep scheduling off.
