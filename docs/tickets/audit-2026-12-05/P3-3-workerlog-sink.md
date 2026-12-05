# P3-3 — `workerlog` scrive in modo sincrono e ingoia gli errori

- **Priorità:** P3
- **Stato:** chiuso
- **Owner canonico:** renderinggen/internal/workerlog

## Evidenze

renderinggen/internal/workerlog/workerlog_sink.go:23-39,54-70

## Fatto duplicato / rischio

Il log per-job è nel percorso di progress e le scritture fallite sono invisibili.

## Criteri di accettazione

- [x] Un errore di scrittura è contato/loggato.
- [x] Il costo per riga è misurato o reso asincrono.
- [x] Il cap resta efficace.

## Risoluzione

Aggiunti un contatore interno e un log una-tantum del primo errore di scrittura. Il costo per riga è ora misurato da `BenchmarkSinkLog` (`workerlog_test.go`): con `-benchtime=200ms -benchmem -count=3` su Intel Xeon E3-12xx v2, Go 1.25, il sink sincrono costa **4298 / 4656 / 4915 ns/op**, **368 B/op**, **5 allocs/op** per record (job_id + parent_job_id). A ~4,6 µs per riga l'async non è giustificato e resta rinviato per non perdere log allo shutdown; il cap esistente resta invariato.
