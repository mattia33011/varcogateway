# Le chiamate si registrano solo su richiesta, e restano in memoria

Varco mostra le singole chiamate di una API, con header e corpi, solo mentre una persona lo chiede: 15 minuti al massimo, le ultime 200, in memoria. La copia la manda il Gateway: Varco scrive accanto al Gateway una policy temporanea che gli fa inviare un access log via OTLP, e la toglie alla fine. Varco non sta mai sul percorso delle richieste. La funzione è spenta finché chi installa non la accende nel chart.

Le vede chi può modificare l'API, come per la richiesta di prova, e non chi può solo leggerla: i corpi possono contenere dati personali.

## Considered Options

- Registrare sempre: comodo per capire un errore già successo, scartata perché copierebbe di continuo il traffico di tutti, con un costo per il Gateway e un archivio di dati personali da governare.
- Conservare le chiamate nel database: scartata perché il database serve a sessioni e Storico (vedi 0003), e un file con i corpi delle richieste andrebbe protetto e ripulito.
- Mettere Varco, o un proxy proprio, davanti ai Backend: funzionerebbe con ogni Gateway, scartata perché un guasto di Varco fermerebbe il traffico.
- Un processore esterno chiamato dal Gateway a ogni richiesta (ext_proc): scartata per lo stesso motivo, e perché rallenta le chiamate.
- Leggere i log dei Pod del Gateway: scartata perché metterebbe i corpi nei log del cluster, dove li leggono altri e restano.
- Una policy sulla rotta, nel namespace di Varco: non servirebbero altri permessi, ma agentgateway accetta la configurazione dell'access log solo sul Gateway.

## Consequences

- È l'unico caso in cui Varco scrive nel namespace di un Gateway. Il permesso esiste solo se la registrazione è accesa, e modifica e cancellazione valgono solo per i nomi di Varco.
- Mentre una API è registrata, il Gateway tiene una copia dei corpi di tutte le sue rotte e manda solo quelli delle API registrate: per questo il tempo è breve e le registrazioni contemporanee sono poche.
- Un Gateway ha una sola configurazione dell'access log: se ne esiste già una di altri, Varco non la tocca e rifiuta di registrare.
- La fine è scritta anche nel filtro della policy: se Varco muore, il Gateway smette comunque di inviare.
- I segreti si riconoscono dal nome dell'header o del parametro. Quelli dentro un corpo non si riconoscono: il pannello lo dice prima di iniziare.
- Il driver descrive la policy e il formato della copia; un'altra implementazione deve dichiarare di saperlo fare (vedi 0002).
