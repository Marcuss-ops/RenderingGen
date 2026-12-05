# P3-1 — Due loop di long-poll duplicati

- **Priorità:** P3
- **Stato:** chiuso (rinviato con motivazione)
- **Owner canonico:** queue/internal/service

## Evidenze

queue/internal/service/service.go:249; queue/internal/service/wait.go:51

## Fatto duplicato / rischio

Notifier + timer + ri-lettura sono implementati due volte.

## Criteri di accettazione

- [ ] Un helper unico gestisce wake/timer/Forget.
- [ ] I test di wait e claim passano.
- [ ] Nessun timer trapelato.

## Risoluzione

**Chiuso senza modifica (rinviato).** I due loop hanno firme e side effect diversi (claim di un job vs attesa di uno stato terminale) e la parte condivisa è intrecciata con timer, `Notifier.Done/Forget` e lease. Estrarre un helper richiede un refactor dei timer e test di race dedicati; il rischio supera il beneficio in questa campagna. Il comportamento resta coperto dai test esistenti di wait/claim.
