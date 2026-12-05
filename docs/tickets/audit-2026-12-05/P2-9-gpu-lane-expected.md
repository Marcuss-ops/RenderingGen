# P2-9 — `check_gpu_lane_profiles.py` hardcodes la topologia

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** profili YAML

## Evidenze

scripts/check_gpu_lane_profiles.py:19; profili YAML; renderinggen/internal/config/lane_parity.go

## Fatto duplicato / rischio

I numeri delle lane sono definiti nei profili e nel gate.

## Criteri di accettazione

- [x] Il gate legge un manifest unico o verifica invarianti.
- [x] `EXPECTED` non è più una seconda SSOT.
- [x] I profili esistenti continuano a passare.

## Risoluzione

`EXPECTED` rimosso. Il gate legge i profili e verifica: ogni ruolo è internamente coerente, `gpu_lanes >= 1`, `pipeline_workers > 0`; i gruppi `native` e `docker` devono concordare. I valori assoluti restano di proprietà dei YAML. `python3 scripts/check_gpu_lane_profiles.py` esce 0.
