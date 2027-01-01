defmodule Orders do
  @moduledoc "Aggregate a batch of order lines without mixing currencies."

  def totals(lines) do
    Enum.reduce_while(lines, {:ok, %{}}, fn
      {currency, qty, cents}, {:ok, amounts}
      when currency in [:usd, :cad] and is_integer(qty) and qty > 0 and is_integer(cents) and
             cents >= 0 ->
        value = qty * cents
        {:cont, {:ok, Map.update(amounts, currency, value, &(&1 + value))}}

      _, _ ->
        {:halt, {:error, :invalid_item}}
    end)
  end
end
