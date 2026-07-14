import { BOOKIUS_SERVICE } from '@sneat/extension-bookius-contract';
import { BookiusService } from './services';
import { provideBookius } from './provide-bookius';

describe('provideBookius', () => {
  it('provides BookiusService and binds it to BOOKIUS_SERVICE', () => {
    const providers = provideBookius();
    expect(providers).toContain(BookiusService);
    expect(providers).toContainEqual({
      provide: BOOKIUS_SERVICE,
      useExisting: BookiusService,
    });
  });
});
