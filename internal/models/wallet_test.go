package models

import "testing"

func TestNationalityBaseCurrencyAndAssetCatalog(t *testing.T) {
	cases := map[string]string{
		"NG": "NGN",
		"GH": "GHS",
		"KE": "KES",
		"ZA": "ZAR",
		"US": "USD",
		"GB": "GBP",
		"BR": "USD", // valid but unsupported local mapping -> USD
		"JP": "USD",
	}
	for nationality, want := range cases {
		if got := BaseCurrencyForNationality(nationality); got != want {
			t.Fatalf("BaseCurrencyForNationality(%q) = %q, want %q", nationality, got, want)
		}
	}
	for _, valid := range []string{"NG", "US", "CA", "BR", "ZZ"} {
		if !IsValidNationality(valid) {
			t.Fatalf("IsValidNationality(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{"", "N", "NGN", "ng", "N1", "N!"} {
		if IsValidNationality(invalid) {
			t.Fatalf("IsValidNationality(%q) = true, want false", invalid)
		}
	}
	if !IsSupportedCurrency("USDT") || !IsSupportedCurrency("USDC") ||
		!IsSupportedCurrency("NGN") || IsSupportedCurrency("RLUSD") || IsSupportedCurrency("SOL") {
		t.Fatal("asset catalog must include fiat + USDT/USDC and exclude RLUSD/SOL")
	}
	if CurrencyDecimals("USDT") != 6 || CurrencyDecimals("USDC") != 6 || CurrencyDecimals("NGN") != 2 {
		t.Fatal("currency decimals are incorrect")
	}
	if NormalizeStablecoinNetwork("polygon_mainnet") != "POLYGON" ||
		NormalizeStablecoinNetwork("eth_mainnet") != "ETHEREUM" ||
		!IsSupportedStablecoinNetwork("polygon") ||
		IsSupportedStablecoinNetwork("TRON") {
		t.Fatal("stablecoin network normalization/validation failed")
	}
	if !IsStablecoinConvertibleFiat("NGN") || !IsStablecoinConvertibleFiat("USD") ||
		IsStablecoinConvertibleFiat("CAD") {
		t.Fatal("stablecoin convertible fiat list is incorrect")
	}
}
