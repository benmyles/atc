exports.format = (currency, cents) => (cents / 100).toFixed(2) + " " + currency;
