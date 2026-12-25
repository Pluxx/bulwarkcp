/** "7.50" or "7,50" in cents; undefined when it is no amount. */
export const cents = (text: string): number | undefined => (/^\d{1,6}([.,]\d{1,2})?$/.test(text.trim()) ? Math.round(Number(text.trim().replace(',', '.')) * 100) : undefined);
