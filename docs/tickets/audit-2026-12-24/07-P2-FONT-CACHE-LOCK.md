# [P2] Caption font cache: lock tenuto durante I/O e chiavi non limitate

Stato: DONE
Priorità: P2
SHA auditato: `eb6fc07`

## Evidenza e impatto

File: `renderinggen/internal/overlay/text_metrics.go:33-100`.

```go
var captionFontMetrics = struct {
	mu    sync.Mutex
	fonts map[string]*sfnt.Font
}{fonts: make(map[string]*sfnt.Font)}

func captionFont(path string) *sfnt.Font {
	captionFontMetrics.mu.Lock()
	defer captionFontMetrics.mu.Unlock()
	if cached, ok := captionFontMetrics.fonts[path]; ok {
		return cached
	}
	data, err := os.ReadFile(path)          // I/O sotto lock globale
	...
	parsed, err := sfnt.Parse(data)         // CPU sotto lock globale
	...
}
```

Problemi:
1. **I/O + parsing sotto mutex globale**: al primo uso di un font, tutti i
   goroutine che compilano caption/subtitle (worker concorrenti o test paralleli)
   si serializzano su `os.ReadFile` e `sfnt.Parse`; con font da centinaia di KB
   è un punto di contenzione reale nella fase `prepareSubtitles`.
2. **Cache non limitata**: `fonts` è keyed da path arbitrario. Oggi i path sono
   pochi font di bundle, ma un chiamante che passa un path per-job (es. file
   temporaneo materializzato) fa crescere la mappa per la vita del processo.
3. La lettura del font avviene anche per ogni riga del gate tramite
   `measuredLineWidthErr` → `gateFont` → `captionFont` (mitigato dal ticket 01,
   che passa il font parsato).

## Procedura

### 1. Riscrivere `captionFont` con load fuori lock e cache bounded

File: `renderinggen/internal/overlay/text_metrics.go`.

```go
const captionFontCacheLimit = 64

func captionFont(path string) *sfnt.Font {
	captionFontMetrics.mu.Lock()
	if cached, ok := captionFontMetrics.fonts[path]; ok {
		captionFontMetrics.mu.Unlock()
		return cached
	}
	captionFontMetrics.mu.Unlock()

	// I/O + parse fuori dal lock: due goroutine sullo stesso path possono
	// caricarlo in parallelo, ma solo il primo inserimento vince.
	parsed := loadCaptionFont(path)

	captionFontMetrics.mu.Lock()
	defer captionFontMetrics.mu.Unlock()
	if cached, ok := captionFontMetrics.fonts[path]; ok {
		return cached
	}
	if len(captionFontMetrics.fonts) >= captionFontCacheLimit {
		for key := range captionFontMetrics.fonts {
			delete(captionFontMetrics.fonts, key)
			break
		}
	}
	captionFontMetrics.fonts[path] = parsed
	return parsed
}

func loadCaptionFont(path string) *sfnt.Font {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	parsed, err := sfnt.Parse(data)
	if err != nil {
		return nil
	}
	return parsed
}
```

Note:
- la cache negativa (nil) resta: un font mancante/corrotto non viene riletto a
  ogni cue;
- il primo che completa l'inserimento vince: due load concorrenti dello stesso
  path producono lo stesso risultato (parse deterministico), nessuna race;
- l'eviction è arbitraria ma il set di font reali è piccolo; in caso di
  >64 path distinti il comportamento è corretto, solo meno cache.

### 2. Test

Nuovo file: `renderinggen/internal/overlay/text_metrics_cache_test.go`.

```go
func TestCaptionFontCacheConcurrentLoad(t *testing.T) {
	// Path inesistente: deve essere cacheato come nil e non causare panici
	// sotto concorrenza.
	path := filepath.Join(t.TempDir(), "missing-font.ttf")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := captionFont(path); got != nil {
				t.Errorf("missing font returned non-nil")
			}
		}()
	}
	wg.Wait()
	if _, ok := captionFontMetrics.fonts[path]; !ok {
		t.Fatal("negative result was not cached")
	}
}

func TestCaptionFontCacheIsBounded(t *testing.T) {
	captionFontMetrics.mu.Lock()
	captionFontMetrics.fonts = map[string]*sfnt.Font{}
	captionFontMetrics.mu.Unlock()
	t.Cleanup(func() {
		captionFontMetrics.mu.Lock()
		captionFontMetrics.fonts = map[string]*sfnt.Font{}
		captionFontMetrics.mu.Unlock()
	})
	for i := 0; i < captionFontCacheLimit+16; i++ {
		captionFont(filepath.Join(t.TempDir(), strconv.Itoa(i)+".ttf"))
	}
	captionFontMetrics.mu.Lock()
	defer captionFontMetrics.mu.Unlock()
	if len(captionFontMetrics.fonts) > captionFontCacheLimit {
		t.Fatalf("cache size %d exceeds limit %d", len(captionFontMetrics.fonts), captionFontCacheLimit)
	}
}
```

Nota: il secondo test azzera lo stato globale della cache; se il package ha già
un test che dipende dalla cache, isolare con `t.Cleanup` il ripristino. È un
test interno al package, non un seam di produzione.

### 3. Verifica

```bash
cd renderinggen
go test -race ./internal/overlay/ -run 'CaptionFont|TextMetrics|Subtitle' -count=1
```

## Definition of done

- [ ] `os.ReadFile`/`sfnt.Parse` non sono più sotto `captionFontMetrics.mu`.
- [ ] La cache ha un limite superiore verificato da test.
- [ ] Test `-race` concorrente verde.
- [ ] Suite overlay invariata.

## Rollback

Revert del commit: comportamento osservabile identico (stesso font parsato o
nil), cambia solo la sincronizzazione.
