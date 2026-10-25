export type MediaType = 'image' | 'video' | 'audio' | 'document' | 'other';

export interface MediaContract {
  type: MediaType;
  url?: string;
  name?: string;
}
