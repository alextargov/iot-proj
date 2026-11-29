import { Injectable, OnDestroy } from '@angular/core';
import { ApolloClient, ApolloLink } from '@apollo/client/core';
import { Apollo } from 'apollo-angular';
import { Observable, Subscription, skip } from 'rxjs';
import { WorkspaceContextService } from '../services/workspace/workspace-context.service';

/** Applies to both HTTP and WebSocket operations, before Apollo writes results. */
export function createSessionLink(context: WorkspaceContextService): ApolloLink {
    return new ApolloLink((operation, forward) => new Observable(observer => {
        const generation = context.generation;
        const subscriptions = new Subscription();
        subscriptions.add(context.generation$.pipe(skip(1)).subscribe(() => {
            observer.error(new Error('Session changed'));
            subscriptions.unsubscribe();
        }));
        subscriptions.add(forward(operation).subscribe({
            next: result => {
                if (context.generation === generation) observer.next(result);
            },
            error: error => { if (context.generation === generation) observer.error(error); },
            complete: () => observer.complete(),
        }));
        return subscriptions;
    }));
}

/** Stop old cache watchers/requests first, then synchronously erase their data. */
export function isolateApolloSessions(client: ApolloClient, context: WorkspaceContextService): Subscription {
    return context.generation$.pipe(skip(1)).subscribe(() => {
        client.stop();
        client.cache.restore({});
    });
}

// WorkspaceService eagerly establishes this lifecycle once Apollo is constructed.
// AuthService and WorkspaceContextService intentionally never depend on Apollo.
@Injectable({ providedIn: 'root' })
export class ApolloSessionIsolationService implements OnDestroy {
    private readonly subscription: Subscription;
    constructor(apollo: Apollo, context: WorkspaceContextService) {
        this.subscription = isolateApolloSessions(apollo.client, context);
    }
    ngOnDestroy(): void { this.subscription.unsubscribe(); }
}
