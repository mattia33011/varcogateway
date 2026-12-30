# Prometheus è facoltativo, e Varco gli fa solo domande fisse

Varco mostra il traffico di una API leggendolo da un Prometheus indicato nella configurazione, se c'è. Non lo installa, non lo cerca da solo e non conserva misure proprie. Il pannello chiede un periodo tra tre, e il backend compone le interrogazioni: il browser non invia mai PromQL. Senza Prometheus tutto il resto funziona, e la pagina del traffico dice che cosa manca.

## Considered Options

- Leggere le metriche direttamente dai Pod del Gateway: nessuna dipendenza, scartata perché dà solo contatori dall'ultimo riavvio, senza andamento nel tempo, e obbliga Varco a sommare le repliche.
- Conservare le misure nel database di Varco: scartata perché rifarebbe male il lavoro di Prometheus, e il database serve solo a sessioni e Storico (vedi 0003).
- Installare Prometheus insieme al chart: scartata perché chi gestisce un cluster di solito ne ha già uno.
- Cercare da solo un Prometheus nel cluster: scartata perché i nomi variano da un'installazione all'altra, e leggere quello sbagliato darebbe numeri falsi.
- Inoltrare a Prometheus le interrogazioni del pannello: più flessibile, scartata perché chi vede una sola API potrebbe leggere le metriche di tutto il cluster.

## Consequences

- I nomi delle metriche appartengono al driver. Dalla 0.6.0 il nucleo chiede dei numeri (richieste, errori del Backend, rifiuti della Chiave e del limite, latenza) e il driver risponde, per ciascuno, con l'interrogazione che lo dà oppure con il motivo per cui non c'è: il pannello mostra il motivo al posto del numero, mai uno zero. Un'altra implementazione del Gateway deve dichiarare i propri, altrimenti il traffico non è disponibile.
- Il driver dice anche se le richieste rifiutate perché il Backend non ha endpoint pronti sfuggono al conteggio: il pannello lo scrive finché dura.
- Chi può vedere una API ne vede il traffico: non c'è un permesso a parte.
- I numeri sono stime di Prometheus, non un conteggio esatto.
- Per domande diverse da quelle fisse si usa Grafana, con la dashboard distribuita insieme al chart.
