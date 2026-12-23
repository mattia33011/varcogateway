// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link, useParams } from "react-router";

import { ApiError } from "@/api/client";
import { BackTo } from "@/components/back-to";
import { explain } from "@/api/explain";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { IssueKey } from "@/apis/issue-key";
import { ApisBox, KeysBox } from "@/consumers/consumer-keys";
import { EditConsumer } from "@/consumers/edit-consumer";
import { sentenceOf } from "@/consumers/look";
import { ConsumerPath } from "@/consumers/path";
import { DeleteConsumer } from "@/consumers/delete-consumer";
import { deletionFailure } from "@/consumers/refusal";
import { useConsumer, useDeleteConsumer } from "@/consumers/use-consumers";

const link = "text-primary underline-offset-4 hover:underline";

const isMissing = (error: Error | null) =>
  error instanceof ApiError && error.status === 404;

function Retry({ onRetry }: { onRetry: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      className="text-foreground"
      onClick={onRetry}
    >
      Try again
    </Button>
  );
}

function ConsumerScreen({ consumerName }: { consumerName: string }) {
  const { consumer, error, failed, outdated, refetch } =
    useConsumer(consumerName);
  const remove = useDeleteConsumer(consumerName);

  if (!consumer) {
    return (
      <Page
        title={consumerName}
        above={<BackTo to="/consumers">Consumers</BackTo>}
      >
        {isMissing(error) ? (
          <EmptyState title="There is no Consumer with this name">
            <Link to="/consumers" className={link}>
              Back to Consumers
            </Link>
          </EmptyState>
        ) : error ? (
          <div role="alert">
            <EmptyState title="The Consumer could not be read">
              <p className="mb-4 break-words">{explain(error)}</p>
              <Retry onRetry={refetch} />
            </EmptyState>
          </div>
        ) : (
          <div role="status" className="flex flex-col gap-3">
            <span className="sr-only">Loading…</span>
            <Skeleton className="h-24 rounded-lg" />
            <Skeleton className="h-48 rounded-lg" />
          </div>
        )}
      </Page>
    );
  }

  return (
    <Page
      title={consumer.name}
      above={<BackTo to="/consumers">Consumers</BackTo>}
      description={sentenceOf(consumer)}
      actions={
        <IssueKey
          consumerName={consumer.name}
          apiNames={consumer.apis.map(({ apiName }) => apiName)}
          disabled={consumer.deleting}
          size="default"
        >
          Create Key
        </IssueKey>
      }
    >
      {isMissing(error) ? (
        <Notice tone="warning" role="alert" title="This Consumer is gone">
          <p>
            It no longer exists: if it was being deleted, the server has
            finished. What follows was read before it went.{" "}
            <Link to="/consumers" className={`${link} underline`}>
              Back to Consumers
            </Link>
          </p>
        </Notice>
      ) : (
        outdated && (
          <Notice tone="warning" role="status">
            <p>
              {failed && error
                ? `The Consumer could not be read again: ${explain(error)} `
                : ""}
              What is shown may be out of date.
            </p>
            <div>
              <Retry onRetry={refetch} />
            </div>
          </Notice>
        )
      )}
      {consumer.deleting && (
        <Notice
          tone="warning"
          role="status"
          title="This Consumer is being deleted"
        >
          <p>
            Its keys stop working and its Accesses are removed. The Consumer
            goes once the server has finished; until then nothing can be added
            to it.
          </p>
        </Notice>
      )}
      {remove.isError && (
        <Notice tone="error" role="alert" title="The Consumer was not deleted">
          <p>{deletionFailure(remove.error)}</p>
        </Notice>
      )}
      <ConsumerPath consumer={consumer} outdated={outdated} />
      <KeysBox consumer={consumer} />
      <ApisBox consumer={consumer} />
      <footer className="flex flex-wrap items-center gap-1 border-t pt-4">
        <EditConsumer consumer={consumer} />
        <span aria-hidden className="flex-1" />
        <DeleteConsumer consumer={consumer} remove={remove} />
      </footer>
    </Page>
  );
}

export function ConsumerPage() {
  const { consumerName = "" } = useParams();
  // Mounted again for another Consumer: answers do not carry over.
  return <ConsumerScreen key={consumerName} consumerName={consumerName} />;
}
