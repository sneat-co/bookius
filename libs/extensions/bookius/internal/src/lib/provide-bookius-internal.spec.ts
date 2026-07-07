import { BOOKIUS_SERVICE } from '@sneat/extension-bookius-contract';
import { BookiusService } from './services';
import { provideBookiusInternal } from './provide-bookius-internal';

describe('provideBookiusInternal', () => {
  it('provides BookiusService and binds it to BOOKIUS_SERVICE', () => {
    const providers = provideBookiusInternal();
    expect(providers).toContain(BookiusService);
    expect(providers).toContainEqual({
      provide: BOOKIUS_SERVICE,
      useExisting: BookiusService,
    });
  });
});
