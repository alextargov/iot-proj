import { ApolloClient, ApolloLink, InMemoryCache, gql } from '@apollo/client/core';
import { Observable, Subscriber, firstValueFrom, filter } from 'rxjs';
import { WorkspaceContextService } from '../services/workspace/workspace-context.service';
import { createSessionLink, isolateApolloSessions } from './session-isolation';

const widgets = gql`query SessionWidgets { widgets { id name } }`;
type Data = { widgets: { __typename: 'Widget'; id: string; name: string }[] };
const data = (account: string): Data => ({ widgets: [{ __typename: 'Widget', id: account, name: `${account} private widget` }] });

describe('Apollo account isolation', () => {
    afterEach(() => {
        localStorage.removeItem('iot.workspace.account-a'); localStorage.removeItem('iot.workspace.account-b');
    });
    function fixture() {
        const context = new WorkspaceContextService(); context.setUser('account-a');
        const requests: Subscriber<any>[] = [];
        const transport = new ApolloLink(() => new Observable(observer => { requests.push(observer); }));
        const client = new ApolloClient({ cache: new InMemoryCache(), link: ApolloLink.from([createSessionLink(context), transport]) });
        const isolation = isolateApolloSessions(client, context);
        return { client, context, requests, dispose: () => { isolation.unsubscribe(); client.stop(); } };
    }
    it('stops old watchers and makes the second account cache-first read fetch its own data', async () => {
        const { client, context, requests, dispose } = fixture();
        try {
            const seen: string[] = [];
            const old = client.watchQuery<Data>({ query: widgets }).subscribe(result => {
                if (result.data?.widgets.length) seen.push(result.data.widgets[0].name);
            });
            requests[0].next({ data: data('A') }); requests[0].complete();
            expect(client.cache.readQuery({ query: widgets })).toEqual(data('A'));
            context.clear(); context.setUser('account-b');
            expect(client.cache.readQuery({ query: widgets })).toBeNull();
            const own = firstValueFrom(client.watchQuery<Data>({ query: widgets }).pipe(filter(result => !!result.data)));
            expect(requests.length).toBe(2);
            requests[1].next({ data: data('B') }); requests[1].complete();
            expect((await own).data?.widgets[0].name).toBe('B private widget');
            expect(seen).not.toContain('B private widget'); old.unsubscribe();
        } finally { dispose(); }
    });
    it('cannot repopulate the new account cache from an old in-flight response', async () => {
        const { client, context, requests, dispose } = fixture();
        try {
            const old = client.query<Data>({ query: widgets }).catch(() => undefined);
            const late = requests[0];
            context.clear(); context.setUser('account-b');
            const own = client.query<Data>({ query: widgets });
            requests[1].next({ data: data('B') }); requests[1].complete(); await own;
            late.next({ data: data('A') }); late.complete(); await old;
            expect(client.cache.readQuery({ query: widgets })).toEqual(data('B'));
            expect(requests.length).toBe(2);
        } finally { dispose(); }
    });
    for (const query of [gql`subscription SessionEvent { event { id name } }`, gql`mutation SessionMutation { updateWidget { id name } }`]) {
    it(`rejects old ${query.definitions[0].kind === 'OperationDefinition' ? query.definitions[0].operation : ''} deliveries even without a cache lifecycle callback`, () => {
        const context = new WorkspaceContextService();
        let downstream!: Subscriber<any>;
        const link = ApolloLink.from([createSessionLink(context), new ApolloLink(() => new Observable(observer => downstream = observer))]);
        const values: unknown[] = []; const errors: unknown[] = [];
        const subscription = ApolloLink.execute(link, { query }, { client: {} as ApolloClient }).subscribe({ next: value => values.push(value), error: error => errors.push(error) });
        context.clear(); downstream.next({ data: data('A') });
        expect(values).toEqual([]); expect(errors.length).toBe(1); expect(downstream.closed).toBeTrue();
        subscription.unsubscribe();
    });
    }
});
