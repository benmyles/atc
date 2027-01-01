defmodule OrdersTest do
  use ExUnit.Case, async: true

  test "a mixed order preserves currencies" do
    lines = [{:cad, 2, 500}, {:usd, 10, 19}, {:cad, 1, 250}]
    assert Orders.totals(lines) == {:ok, %{cad: 1250, usd: 190}}
  end

  test "invalid lines cancel the batch" do
    for bad <- [{:eur, 1, 50}, {:usd, 0, 50}, {:usd, 1, -10}, nil] do
      assert Orders.totals([{:usd, 2, 99}, bad]) == {:error, :invalid_item}
    end
  end
end
