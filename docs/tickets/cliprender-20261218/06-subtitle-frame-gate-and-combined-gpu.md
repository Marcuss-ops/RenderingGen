# RenderingGen #6 (CR-06) — Gate sottotitoli pre-NVENC e certificazione GPU combinata

**Stato:** PARZIALE — gate Go implementato; gate C++ e bundle font Chronon3D
staged ma build/test/commit ancora da completare. Lo smoke Vulkan nativo
320×180 è passato sul binario live; la matrice A–I non è partita perché la
ricerca media ANN fallisce con PostgreSQL `127.0.0.1:16432` non disponibile.
**Data:** 2026-12-18.

## 1. Gate pre-NVENC (implementato)
File: `renderinggen/internal/overlay/subtitle_frame_gate.go`, chiamato in
`renderinggen/internal/processor/prepare_stages.go:prepareSubtitles` subito
dopo `overlay.BurnASSIntoPlanTyped` e prima della ricostruzione del package
/Chronon/NVENC.

`ValidateSubtitleBurn(plan, box, fontFile)` verifica fail-closed:
- box positivo, dentro canvas e nella banda bassa (bottom-center);
- font parsabile obbligatorio; ogni rune ha un glifo (no tofu);
- ogni layer `subtitle_cue_*` è di tipo text, non vuoto, ≤2 righe;
- altezza necessaria `ceil(lines * fontSize * 1.25) <= box.Height + 1`;
- larghezza reale di ogni riga (metriche sfnt) `<= box.Width + 0.5`;
- durata positiva e finestra dentro i frame clip;
- almeno una cue se il burn è richiesto;
- nessuna sovrapposizione tra cue (ordinamento per `StartFrame`):
  una sola caption attiva per frame.
Riporta `SubtitleBurnReport{cues, max_lines, max_width, box_width}` loggato
nel worker.

Test: `renderinggen/internal/overlay/subtitle_frame_gate_test.go` (7 test verdi:
due righe valide; 3 righe; overlap; riga oltre box con metriche reali; glifo
mancante; box fuori canvas/non bottom; font mancante/zero cue/box basso).

## 2. Font bundle (implementato)
`assets/fonts` contiene 26 TTF runtime (Anton, Bebas Neue, Impact, Roboto Bold,
Manrope, DM Sans, Instrument Sans, Plus Jakarta, Sora, Space Grotesk, Outfit,
Urbanist, Google Sans, Changa One, DM Serif Display/Italic, Montserrat Bold).
`runtimeFontsByFamily` in `internal/overlay/official_presets.go` esteso con le
nuove famiglie; test `TestRuntimeFontResolverHasNoDuplicateAssetPaths` verde
(rimosso alias `montserrat_bold` duplicato). `assets.go` embedda `fonts/*.ttf`:
se serve SF Pro (`.otf`) nel burn, estendere l'embed.

## 3. Certificazione GPU combinata (parziale)
Matrice completa nel ticket PipelineGen `docs/tickets/cliprender-subtitles-20261218/10-renderinggen-gpu-combined-certification.md`.
In sintesi: 12 light leak, SFX fino a 8 cue ≤300 ms con auto-sync sul leak,
sottotitoli ≤2 righe bottom-center con stile canonico e font reali, sorgenti
audio corte/mute, verifica frame+audio+cache+remote-assembly.

Evidenza host: `chronon3d_cli render --plan ... --backend vulkan
--gpu-hot-path-mode require_gpu_native --video-sink raw` ha prodotto un frame
RGBA 320×180 (230400 byte), lane `vulkan_native`, SHA-256
`52c4cdbb0eb526ad64a435d5be68bcb1144e2642016524bb3bb1f7a82298a588`; GPU
2.878 MiB usati / 13.100 MiB liberi a fine smoke. `doctor --deep` resta
incompleto perché il binario live è stato compilato con C ABI off.

Passi ancora necessari:
1. completare build seriale e test C++ del gate e fix Vulkan; committare il
   bundle Chronon3D tracciando i 26 TTF e le licenze disponibili;
2. ripristinare PostgreSQL media API o rendere disponibile un asset attivo
   selezionabile tramite ANN; quindi eseguire payload A–I e la prova batch;
3. allegare ffprobe/volumedetect, frame, cache e remote-assembly al ticket.

## 4. Residui
- OCR burned-in dichiarato FUORI SCOPE (decisione operatore 2026-12-18): non richiesto.
- Gate C++ lato Chronon3D: implementato localmente ma build/test/commit pending.
- Certificazione reale A–I bloccata dall'indice media non disponibile; lo smoke
  Vulkan bare-metal conferma che il driver host è utilizzabile.
