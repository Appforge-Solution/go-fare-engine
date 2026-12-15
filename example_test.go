package fare_test

import (
	"fmt"
	"log"
	"time"

	fare "github.com/Appforge-Solution/go-fare-engine"
)

func ExampleSettle() {
	gross, err := fare.FromMajor(19.95, fare.EUR)
	if err != nil {
		log.Fatal(err)
	}
	s, err := fare.Settle(fare.SettlementInput{
		GrossFare:         gross,
		Tolls:             fare.Money{Amount: 200, Currency: fare.EUR},
		PromoDiscount:     fare.Money{Amount: 300, Currency: fare.EUR},
		VATRateBps:        1900,
		CommissionRateBps: 1500,
	})
	if err != nil {
		log.Fatal(err)
	}
	if err := s.VerifyInvariants(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(s.RiderTotalCharge.Amount, s.DriverTotalTransfer.Amount)
	fmt.Println(s.VATAmount.Amount, s.PlatformCommission.Amount, s.DriverPayout.Amount)
	// Output:
	// 1895 1625
	// 319 251 1425
}

func ExampleCalculateFare() {
	tariff := fare.Tariff{
		BaseFare:          fare.Money{Amount: 300, Currency: fare.EUR},
		PerKmRate:         fare.Money{Amount: 200, Currency: fare.EUR},
		PerMinRate:        fare.Money{Amount: 50, Currency: fare.EUR},
		CrossoverSpeedKPH: 15,
	}
	trip := fare.Trip{DistanceMeters: 1000, DurationSeconds: 360}
	bill, err := fare.CalculateFare(tariff, trip, "")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(bill.Base.Amount, bill.DistanceComponent.Amount, bill.WaitingComponent.Amount, bill.Subtotal.Amount)
	// Output: 300 200 100 600
}

func ExampleEvaluateMeterCap() {
	tariff := fare.Tariff{
		BaseFare:          fare.Money{Amount: 300, Currency: fare.EUR},
		PerKmRate:         fare.Money{Amount: 200, Currency: fare.EUR},
		PerMinRate:        fare.Money{Amount: 50, Currency: fare.EUR},
		CrossoverSpeedKPH: 15,
	}
	taxi := fare.Route{DistanceKM: 10, DurationMinutes: 18}
	car := fare.Route{DistanceKM: 8, DurationMinutes: 30}
	actual := fare.Money{Amount: 4200, Currency: fare.EUR}
	check, err := fare.EvaluateMeterCap(tariff, taxi, car, actual, fare.CapOptions{
		ToleranceMultiplier: 1.15,
		FixedBuffer:         fare.Money{Amount: 100, Currency: fare.EUR},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(check.HonestBound.Amount, check.Cap.Amount, check.Status)
	// Output: 3800 4470 warning
}

func ExamplePriceMarket() {
	policy := fare.MarketPolicy{
		Surge: fare.SurgePolicy{
			Location:      time.UTC,
			Windows:       []fare.SurgeWindow{{StartMinute: 22 * 60, EndMinute: 3 * 60, Multiplier: 1.5}},
			Zones:         map[string]fare.ZoneDemand{"airport": {Multiplier: 1.2}},
			MaxMultiplier: 1.7,
		},
		Corridors: []fare.Corridor{
			{From: "airport", To: "centre", Priority: 10, Mode: fare.Cap, Fare: fare.Money{Amount: 3500, Currency: fare.EUR}},
		},
		StopMultiplier: 1.1,
		StopFee:        fare.Money{Amount: 100, Currency: fare.EUR},
	}
	quote, err := fare.PriceMarket(policy, fare.MarketRequest{
		MeteredFare: fare.Money{Amount: 2500, Currency: fare.EUR},
		From:        "airport", To: "centre", At: time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC),
		AdditionalStops: 1, Tolls: fare.Money{Amount: 200, Currency: fare.EUR},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(quote.GrossFare.Amount, quote.Total.Amount)
	// Output: 3950 4150
}
