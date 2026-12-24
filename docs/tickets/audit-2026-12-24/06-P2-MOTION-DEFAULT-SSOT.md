# [P2] Default motion pool duplicati in più tabelle (rischio semantic drift)

Stato: DONE
Priorità: P2
SHA auditato: `eb6fc07`

## Evidenza e impatto

Nel package `overlay` le liste di motion usate come fallback automatico sono
costruite in **tre punti diversi**, ognuno con regole proprie:

- `semantic_image_compile.go:424` `runtimeDefaultImageMotionIDs`: famiglie
  hardcoded `"overlay_v3_image"`, `"image_25d_clean_v1"`, `"editorial_image_v1"`
  + `cameraPanMotionIDs`.
- `semantic_image_compile.go:443` `runtimeDefaultCaptionMotionIDs`: scan di
  `motion.Registry.List()` filtrato con `motionAdmitsTarget(id, TargetCaption)`.
- `entity_card_layout.go:330` `entityCaptionMotionPool = selectableEntityCaptionMotions()`:
  tre categorie hardcoded (`entity_caption_v1`, `trump_entity_text_v1`,
  `entity_card_v1`), filtro `retiredEntityCaptionMotions`, filtro
  `entityCaptionMotionSelectable`, più le caption motion di
  `premiumEntityStyles`.
- `text_spec.go:147` `runtimeDefaultPhraseMotionPools`: derivato correttamente
  dal catalogo (`motion.PhraseMotionIDsForWords`).

Il rischio è **semantic drift** (stessa conoscenza espressa più volte): una
nuova famiglia/categoria nel catalogo `motion` o un nuovo `retired` deve essere
ricordato in più builder. I test esistenti (`entity_style_registry_test.go`,
`entity_card_layout_test.go`, `image_group_camera_pan_test.go`) pinnano i tre
pool separatamente ma non esiste un unico punto in cui la policy di default sia
dichiarata e verificata contro il catalogo.

## Procedura

### 1. Centralizzare i builder in un file dedicato

Nuovo file: `renderinggen/internal/overlay/default_motions.go`. Sposta qui i
tre builder, mantenendo invariati i nomi dei `var` (i test li referenziano) ma
sostituendo i corpi con chiamate a un unico descrittore dichiarativo.

```go
package overlay

import (
	"sort"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// defaultMotionSource is one declarative rule that projects the canonical
// motion catalog onto an automatic-selection pool. Every pool in the overlay
// is built from this table, so adding a family or retiring an id is a one-line
// change in ONE place and the parity test covers all pools at once.
type defaultMotionSource struct {
	name       string
	families   []string // categories/families selected through the registry
	extra      []string // explicit ids appended after selection
	target     string   // Target* admission filter; empty = no admission filter
	dropRetired bool    // exclude retiredEntityCaptionMotions
	extraStyles bool    // append premiumEntityStyles caption motions
}

var defaultMotionSources = []defaultMotionSource{
	{
		name:     "image",
		families: []string{"overlay_v3_image", "image_25d_clean_v1", "editorial_image_v1"},
		extra:    cameraPanMotionIDs,
	},
	{
		name:        "caption",
		target:      TargetCaption,
		dropRetired: true,
	},
	{
		name:        "entity_caption",
		families:    []string{"entity_caption_v1", "trump_entity_text_v1", "entity_card_v1"},
		dropRetired: true,
		extraStyles: true,
	},
}

func buildDefaultMotionPool(src defaultMotionSource) []string {
	var candidates []string
	for _, family := range src.families {
		candidates = append(candidates, motion.Registry.SelectableCategoryMotionIDs(family)...)
	}
	candidates = append(candidates, src.extra...)
	if src.target != "" && len(src.families) == 0 {
		// Catalog-wide projection (e.g. caption): walk the registry once.
		for _, id := range motion.Registry.List() {
			if motionAdmitsTarget(id, src.target) {
				candidates = append(candidates, id)
			}
		}
	}
	if src.extraStyles {
		for _, style := range premiumEntityStyles {
			if entityCaptionMotionSelectable(style.CaptionMotionID) {
				candidates = append(candidates, style.CaptionMotionID)
			}
		}
	}
	pool := candidates[:0]
	for _, id := range candidates {
		if src.dropRetired {
			if _, retired := retiredEntityCaptionMotions[id]; retired {
				continue
			}
		}
		if src.name == "entity_caption" && !entityCaptionMotionSelectable(id) {
			continue
		}
		if src.target != "" && !motionAdmitsTarget(id, src.target) {
			continue
		}
		pool = append(pool, id)
	}
	sort.Strings(pool)
	return motion.CompactMotionIDs(pool)
}

func buildDefaultMotionPools() map[string][]string {
	out := make(map[string][]string, len(defaultMotionSources))
	for _, src := range defaultMotionSources {
		out[src.name] = buildDefaultMotionPool(src)
	}
	return out
}
```

Nell'init del package (o come var) esporre le proiezioni usate altrove:

```go
var defaultMotionPools = buildDefaultMotionPools()
```

### 2. Sostituire i tre builder esistenti

- `semantic_image_compile.go`: eliminare il corpo `func() []string { ... }` di
  `runtimeDefaultImageMotionIDs` e `runtimeDefaultCaptionMotionIDs`; lasciare:

  ```go
  var runtimeDefaultImageMotionIDs = defaultMotionPools["image"]
  var runtimeDefaultCaptionMotionIDs = defaultMotionPools["caption"]
  ```
- `entity_card_layout.go`: sostituire
  `var entityCaptionMotionPool = selectableEntityCaptionMotions()` con
  `var entityCaptionMotionPool = defaultMotionPools["entity_caption"]`.
  `selectableEntityCaptionMotions()` diventa inutilizzata: rimuoverla
  (il `deadcode` in CI fallirebbe comunque) o lasciarla come thin wrapper solo
  se testata direttamente; verificare con:
  `grep -rn selectableEntityCaptionMotions renderinggen/internal/`.
  Se i test la chiamano, aggiornarli per usare il pool.

Attenzione all'ordine di inizializzazione: `defaultMotionPools` usa
`premiumEntityStyles`, `retiredEntityCaptionMotions`, `cameraPanMotionIDs` e
`motionAdmitsTarget`. In Go, gli initializer di package vengono valutati in
ordine di dipendenza, quindi funziona anche se `defaultMotionSources` è
dichiarato prima; per evitare dipendenze circolari di inizializzazione,
dichiarare `defaultMotionPools` come `var` calcolato da una funzione (come sopra)
in un file che importa `motion`, senza riferimenti a variabili definite dopo
nello stesso file. Se il compilatore segnala initialization loop, spostare le
tabelle `retiredEntityCaptionMotions` e `premiumEntityStyles` negli stessi file
esistenti e referenziarle nel builder (nessun ciclo perché sono letterali).

### 3. Test di invariante unico

Nuovo file: `renderinggen/internal/overlay/default_motions_test.go`.

```go
func TestDefaultMotionPoolsAreCatalogProjections(t *testing.T) {
	wantAdmission := map[string]string{
		"image":          TargetImage,
		"caption":        TargetCaption,
		"entity_caption": "",
	}
	for _, src := range defaultMotionSources {
		pool := defaultMotionPools[src.name]
		if len(pool) == 0 {
			t.Fatalf("pool %s is empty", src.name)
		}
		if !sort.StringsAreSorted(pool) {
			t.Fatalf("pool %s is not sorted", src.name)
		}
		seen := map[string]bool{}
		for _, id := range pool {
			if seen[id] {
				t.Fatalf("pool %s contains duplicate %q", src.name, id)
			}
			seen[id] = true
			if _, err := resolveMotionDefinition(id); err != nil {
				t.Fatalf("pool %s contains unregistered motion %q: %v", src.name, id, err)
			}
			if want := wantAdmission[src.name]; want != "" && !motionAdmitsTarget(id, want) {
				t.Fatalf("pool %s contains %q which does not admit target %s", src.name, id, want)
			}
			if src.dropRetired {
				if _, retired := retiredEntityCaptionMotions[id]; retired {
					t.Fatalf("pool %s contains retired motion %q", src.name, id)
				}
			}
		}
	}
}
```

I test esistenti (`entity_style_registry_test.go:332`, `image_group_camera_pan_test.go:242`,
`entity_card_layout_test.go:258`) continuano a funzionare perché i nomi dei var
non cambiano.

### 4. Verifica

```bash
cd renderinggen
go test ./internal/overlay/ -run 'DefaultMotion|EntityStyle|Caption|CameraPan' -count=1
go run golang.org/x/tools/cmd/deadcode@v0.36.0 -test ./internal/overlay/
```

## Definition of done

- [ ] Un solo `defaultMotionSources` + `buildDefaultMotionPool` produce image,
      caption ed entity-caption pool.
- [ ] I tre `var` esistenti sono proiezioni di `defaultMotionPools`, non builder
      duplicati.
- [ ] Test di invariante unico su registrazione, sort, unicità, target, retired.
- [ ] `go test ./internal/overlay/ -count=1` verde e nessun deadcode nuovo.

## Rollback

Revert del commit: i nomi dei var e i valori dei pool restano identici, nessun
cambio di comportamento o contratto.
