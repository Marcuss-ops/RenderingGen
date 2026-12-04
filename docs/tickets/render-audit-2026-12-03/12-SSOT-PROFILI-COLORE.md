# RG-AUD-12 — Vocabolario dei profili colore duplicato nel compilatore

- **Stato:** DONE
- **Priorità:** P1
- **Repo:** RenderingGen
- **Origine:** analisi 2026-12-03 (follow-up dell'audit)

## Evidenza

`canonicalProfileColorSpace` in `renderinggen/internal/overlay/compiler.go`
elencava cinque ID profilo come stringhe letterali:

```go
case "VELOX_ASSEMBLY_READY_V1", "VELOX_ASSEMBLY_READY_V2",
    "VELOX_OVERLAY_VIDEO_ONLY_V1", "VELOX_OVERLAY_VIDEO_ONLY_V2",
    "VELOX_OVERLAY_VIDEO_ONLY_V3":
```

`renderinggen/internal/media/profile.go` definisce gli stessi ID come costanti e
possiede già il fatto (`OutputProfile.ColorSpace = "bt709"`). Due
rappresentazioni non collegate: un profilo registrato con BT.709 poteva perdere
la dichiarazione di colore senza che nessun test lo vedesse, e un profilo nuovo
doveva ricordarsi di aggiungere una seconda voce in un altro package.

## Correzione

- `media.OutputProfile.ChrononColorSpace()` traduce il fatto del registro
  (`bt709`) nel vocabolario Chronon (`rec709`).
- `media.CanonicalColorSpace(id)` risolve l'ID nel registro e distingue «nessun
  colore pinnato» da «profilo sconosciuto».
- `media.ProfileIDs()` espone il registro ai test di contratto.
- `overlay.canonicalProfileColorSpace` delega al registro: nessun ID letterale
  nel compilatore.

## Criteri di accettazione

- [x] Il compilatore non elenca più ID profilo.
- [x] Test anti-divergenza su **tutti** i profili registrati
      (`compiler_profile_colorspace_test.go`): il valore compilato coincide con
      il fatto del registro per ogni profilo, e un profilo che non pinna colore
      non ne inventa uno.
- [x] I cinque profili certificati restano `rec709`, referenziati tramite le
      costanti `media` (non stringhe), così un rename fallisce nel test.
- [x] Profilo non registrato → stringa vuota (default Chronon).

## Verifica

```sh
cd renderinggen
go build ./...
go test ./internal/overlay -run 'TestCanonicalProfileColorSpace' -count=1
```
