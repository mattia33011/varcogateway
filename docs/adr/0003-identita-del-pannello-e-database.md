# Il pannello agisce con la propria identità; database solo per sessioni e Storico

Varco scrive nel cluster con il proprio `ServiceAccount`, dopo aver verificato con una `SubjectAccessReview` i permessi della persona entrata con OIDC. Sessioni revocabili e Storico stanno in un database SQLite su volume persistente; la configurazione resta nelle risorse del cluster.

## Considered Options

- Impersonare la persona: l'audit del cluster resterebbe fedele, scartata perché il permesso di impersonare è molto pericoloso.
- Inoltrare il token OIDC all'API server: scartata perché richiede di configurare OIDC sull'API server.
- Nessun database, sessione in un cookie cifrato: meno componenti, scartata perché l'uscita non invaliderebbe la sessione e non ci sarebbe uno storico.
- PostgreSQL, installato dal chart o esterno: permetterebbe più repliche, scartata perché è un servizio in più per un solo Operatore.

## Consequences

- Nell'audit del cluster compare Varco: l'autore va registrato da Varco, e un errore nel suo controllo dei permessi non è fermato dal cluster.
- Una sola replica, con una breve interruzione del pannello a ogni aggiornamento; serve una `StorageClass`.
- Il controller non deve dipendere dal database.
- Passare a PostgreSQL richiederà una migrazione.
