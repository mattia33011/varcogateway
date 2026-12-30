# Il pannello agisce con la propria identità; database solo per sessioni e Storico

Varco scrive nel cluster con il proprio `ServiceAccount`, dopo aver verificato con una `SubjectAccessReview` i permessi della persona entrata con OIDC. Sessioni revocabili e Storico stanno in un database; la configurazione resta nelle risorse del cluster.

Il database è SQLite su volume persistente, con una replica sola, oppure un PostgreSQL che dà l'Operatore, con due repliche di default. Con PostgreSQL tutte le repliche servono il pannello e una alla volta esegue il controller: la sceglie una `Lease`. Chi la perde non scrive più nel cluster e il suo processo termina. SQLite resta il default e non cambia per chi non attiva l'opzione.

## Considered Options

- Impersonare la persona: l'audit del cluster resterebbe fedele, scartata perché il permesso di impersonare è molto pericoloso.
- Inoltrare il token OIDC all'API server: scartata perché richiede di configurare OIDC sull'API server.
- Nessun database, sessione in un cookie cifrato: meno componenti, scartata perché l'uscita non invaliderebbe la sessione e non ci sarebbe uno storico.
- PostgreSQL installato dal chart: scartata, è un servizio in più da curare per chi ha un solo Operatore. Prima era scartato anche quello esterno; ora è facoltativo, perché un aggiornamento o un nodo perso non fermi il pannello.
- Lasciare alla sola libreria l'elezione: scartata. Se l'API server non risponde, prova a restituire la `Lease` prima di fermare il controller, e per qualche secondo potrebbero scrivere in due.
- La chiave del cookie di accesso derivata dal segreto OIDC: scartata, permetterebbe di indovinare fuori linea un segreto debole. È casuale e sta nel database.

## Consequences

- Nell'audit del cluster compare Varco: l'autore va registrato da Varco, e un errore nel suo controllo dei permessi non è fermato dal cluster.
- Con SQLite: una sola replica, con una breve interruzione del pannello a ogni aggiornamento; serve una `StorageClass`.
- Con PostgreSQL le repliche si dicono nel database ciò che prima stava in memoria: blocchi, prova in corso di una persona, chiave dell'accesso, stati confermati. Senza PostgreSQL il pannello non risponde.
- Il controller non deve dipendere dal database: senza PostgreSQL continua, e la replica che guida resta la stessa.
- Durante un aggiornamento due versioni usano le stesse tabelle: una migrazione di PostgreSQL può solo aggiungere, e un test lo controlla.
- Passare a PostgreSQL si fa a Varco fermo: lo Storico si copia, le sessioni no, e il volume resta per tornare indietro.
- Le Chiamate registrate non passano dal database: le tiene il registratore, e ogni replica le legge da lì (ADR 0005).
