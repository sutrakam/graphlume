import { Charges } from "./resources/charges";

/** Options for a client. */
export interface ClientOptions {
  /** The API version to pin. */
  apiVersion?: string;
  timeout?: number;
}

/** Payments is the entry point to the API. */
export declare class Payments {
  constructor(apiKey: string, options?: ClientOptions);
  /** The charges resource. */
  readonly charges: Charges;
  private readonly key;
  static readonly VERSION: string;
}

declare function internalHelper(): void;

/** createClient makes a client with the default options. */
export declare function createClient(
  apiKey: string,
  options?: ClientOptions,
): Payments;

export type Currency = "usd" | "eur";

export default Payments;
