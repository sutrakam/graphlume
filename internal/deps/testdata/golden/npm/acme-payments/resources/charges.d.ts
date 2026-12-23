/** A charge. */
export interface Charge {
  id: string;
  amount: number;
  captured: boolean;
}

export interface ChargeCreateParams {
  amount: number;
  currency: string;
  capture?: boolean;
}

export declare class Charges {
  /** Creates a charge. */
  create(params: ChargeCreateParams): Promise<Charge>;
  /** Captures an authorised charge, for at most its amount. */
  capture(id: string, amount?: number): Promise<Charge>;
  retrieve(id: string): Promise<Charge>;
}

export declare namespace Charges {
  /** Parameters of a list call. */
  interface ListParams {
    limit?: number;
  }
}
