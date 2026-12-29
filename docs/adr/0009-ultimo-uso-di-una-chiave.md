# Il Verificatore scrive il giorno dell'ultimo uso di una Chiave

Chi deve revocare una Chiave vecchia vuole sapere se qualcuno la usa ancora. Il Verificatore scrive nello `status` della `Key` l'**ultimo giorno** in cui un Gateway ha fatto passare una richiesta con quella Chiave: un solo valore, senza ora, senza elenco e senza indirizzi. Il controller scrive accanto da quale giorno ogni Gateway che accetta la Chiave racconta l'uso; se uno non lo fa, il pannello non dice mai che la Chiave non è usata.

Su Envoy Gateway il Verificatore vede già ogni richiesta. Su agentgateway è facoltativo (`verifier.enabled`): il proxy controlla la Chiave da sé e poi gliene dice il **nome**, mai il valore, con `extAuth` e `FailOpen`. Le API non ne dipendono.

## Considered Options

- Un `ConfigMap` scritto dal Verificatore: scartata. Chi scrive i `ConfigMap` del namespace può aggiungere hash e aprire le API.
- Metriche o access log del Gateway: scartate, si configurano sull'intero Gateway e l'access log è già della Registrazione.
- Varco che chiede a ogni replica: scartata, il dato si perde quando il Verificatore riparte.
- L'ora, o un elenco degli usi: scartate. Per decidere basta il giorno, e una Chiave può ricondurre a una persona.

## Consequences

- Il Verificatore ha un permesso di scrittura, `keys/status: patch`. Può alterare lo stato mostrato di una Chiave, non aprire un'API: ciò che un Gateway accetta viene dallo `spec`, che non può né leggere né scrivere.
- Ogni replica scrive al massimo una volta al giorno per Chiave. Una scrittura fallita viene ritentata e non ferma nessuna richiesta.
- Il confine dei driver ha in più `Capabilities.LastUse`. Un terzo driver il cui Gateway chiede già al Verificatore non scrive altro.
- Su agentgateway chi, dentro il cluster, conosce il nome di una Chiave può farla sembrare usata.
