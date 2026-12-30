# Does your Playwright test check the final checkout total?

A buyer sees “Booking #1 confirmed for $20.00”. The shop stores $25.
A test that reads only the confirmation passes. To review an existing test,
ask the coding agent to identify the expected amount and the source of the
actual amount for every assertion.

## Read the two checks side by side

In the [ticket shop spec](../examples/ticket-shop/tests/booking.spec.ts#L23-L29)
a $25 seat with a $5 discount should cost $20. These two lines protect
different parts of that requirement.

```ts
await expect(page.getByRole('status')).toHaveText('Booking #1 confirmed for $20.00');
expect(await savedOrders(request)).toEqual([{number: 1, totalCents: 2000}]);
```

The first assertion checks what the page displays. The second reads the
orders endpoint and checks the number of orders, the order number and the
stored total in cents. Neither line checks a real payment processor.

## Test the claim without changing the spec

Follow the [shop setup](../examples/ticket-shop/README.md#run-the-ticket-shop).
In `examples/ticket-shop`, run these separately in a POSIX shell.
The last command activates the synthetic discount defect.

```sh
9l assess tests/booking.spec.ts --titles --format json
9l run tests/booking.spec.ts --retries 0 --format json
SHOP_FAULT=discount 9l run tests/booking.spec.ts --pass-env SHOP_FAULT --retries 0 --format json
```

[Source assessment](test-assessment.md) gives the reviewer a starting point.
It cannot decide whether a business rule is correct. The healthy run passed
all three tests. With the defect, only the saved-total assertion failed,
on 2500 versus 2000. That is evidence for this specific discount error.
A timeout or failure during setup would leave the question open.

## Ask for a review before a repair

> Keep the test unchanged. Cite the line that compares a value with the required
> final amount. Follow any helper to the data it reads. Is that the displayed,
> saved or charged amount? Flag an expectation calculated from the same
> potentially wrong value as the actual result. List anything you cannot verify.

Use a disposable local fixture for defect experiments. To practice adding
a missing assertion, try the [checkout tutorial](../demo/first-run/README.md).
