# [P1] Fan-out goroutine non limitato in prescale e finalizer

Stato: DONE
Priorità: P1
SHA auditato: `eb6fc07`

## Evidenza e impatto

Due funzioni del package `processor` creano **una goroutine per elemento**
prima di limitare il lavoro con un semaforo acquisito **dentro** la goroutine:

1. `renderinggen/internal/processor/prescale_images.go:149-172`
   (`runImagePrescales`): `for _, asset := range order { go func(asset){ sem <- struct{}{} ... } }`
2. `renderinggen/internal/processor/finalization.go:347-370`
   (`parentInputPaths`): `for index, child := range children { go func(index, child){ sem <- struct{}{} ... } }`

La concorrenza di lavoro è limitata (`prescaleWorkers`, `parentInputFetchConcurrency`),
ma il numero di goroutine vive è pari a `len(order)` / `len(children)`. Con un
batch P4 grande (centinaia/migliaia di segmenti) o una plan con molte immagini,
si allocano migliaia di stack di goroutine bloccate sul canale, con pressione su
memoria e scheduler; la latenza di avvio del pool peggiora e il profilo di
memoria del processo worker diventa dipendente dalla cardinalità del batch.

Il pattern corretto è acquisire il token **prima** dello `spawn`: il numero di
goroutine non supera mai il limite. Le due funzioni sono nello stesso package,
quindi conviene un unico helper.

## Procedura

### 1. Aggiungere l'helper `forEachBounded`

Nuovo file: `renderinggen/internal/processor/bounded_parallel.go`.

```go
package processor

import "sync"

// forEachBounded runs fn(0..n-1) with at most limit goroutines alive at once.
// The token is acquired BEFORE the goroutine is created, so the goroutine count
// is bounded by limit regardless of n. fn must not assume any execution order.
func forEachBounded(n, limit int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}(i)
	}
	wg.Wait()
}
```

Test: `renderinggen/internal/processor/bounded_parallel_test.go`.

```go
func TestForEachBoundedLimitsConcurrency(t *testing.T) {
	const n, limit = 64, 5
	var active, peak atomic.Int64
	seen := make([]bool, n)
	forEachBounded(n, limit, func(i int) {
		seen[i] = true
		cur := active.Add(1)
		for {
			p := peak.Load()
			if cur <= p || peak.CompareAndSwap(p, cur) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		active.Add(-1)
	})
	if peak.Load() > limit {
		t.Fatalf("peak concurrency = %d, want <= %d", peak.Load(), limit)
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("index %d not visited", i)
		}
	}
}
```

Eseguire con `-race`.

### 2. Riscrivere `runImagePrescales`

File: `renderinggen/internal/processor/prescale_images.go`.

Sostituire il blocco `sem/wg/goroutines` con l'helper e un risultato indicizzato
(elimina anche il mutex sul map):

```go
func runImagePrescales(root string, order []string, bounds map[string]int, cacheDir string, sourceHashes map[string]string) (map[string]prescaleResult, []prescaledImage, error) {
	indexed := make([]prescaleResult, len(order))
	forEachBounded(len(order), prescaleWorkers, func(i int) {
		asset := order[i]
		image, ok, err := prescaleOneImage(root, asset, bounds[asset], cacheDir, sourceHashes[asset])
		indexed[i] = prescaleResult{image: image, ok: ok, err: err}
	})
	results := make(map[string]prescaleResult, len(order))
	for i, asset := range order {
		results[asset] = indexed[i]
	}
	// Errors are reported in the deterministic first-appearance order, not by
	// whichever goroutine happened to finish first.
	out := make([]prescaledImage, 0, len(order))
	for _, asset := range order {
		result := results[asset]
		if result.err != nil {
			return nil, nil, result.err
		}
		if result.ok {
			out = append(out, result.image)
		}
	}
	return results, out, nil
}
```

Rimuovere import non più usati (`sync`) se non usati altrove nel file.

### 3. Riscrivere `parentInputPaths`

File: `renderinggen/internal/processor/finalization.go`.

```go
func (f *ParentFinalizer) parentInputPaths(ctx context.Context, children []*queue.Job) ([]string, error) {
	inputs := make([]string, len(children))
	errs := make([]error, len(children))
	forEachBounded(len(children), parentInputFetchConcurrency, func(index int) {
		child := children[index]
		path, _, err := f.store.LocalPath(ctx, child.Artifact.StorageKey)
		if err != nil {
			errs[index] = fmt.Errorf("chunk %d local path: %w", child.ChunkIndex, err)
			return
		}
		inputs[index] = path
	})
	for index, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("chunk %d of %d: %w", index, len(children), err)
		}
	}
	return inputs, nil
}
```

Le scritture su posizioni distinte di slice distinte (`inputs[index]`,
`errs[index]`) sono data-race free per costruzione (indici unici).

### 4. Verifica

```bash
cd renderinggen
go test -race ./internal/processor/ -run 'Prescale|ParentInput|ForEachBounded' -count=1
go test ./internal/processor/ -count=1
```

## Definition of done

- [ ] `forEachBounded` usato da `runImagePrescales` e `parentInputPaths`.
- [ ] Nessuna delle due funzioni crea più di `limit` goroutine.
- [ ] Test con `-race` che dimostra il picco di concorrenza <= limite.
- [ ] Semantica errori ed ordine di output invariata (test esistenti verdi).

## Rollback

Revert del commit: helper interno al package processor, nessun cambio di firma
pubblica, nessun contratto wire.
