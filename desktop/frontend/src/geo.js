/**
 * Geographic lookup & clustering utilities for vpnban map.
 * Provides accurate city and country-code coordinates when provider catalogs
 * omit explicit lat/lng fields, plus region bounding boxes for map navigation.
 */

window.VPNBanGeo = (() => {
  const REGION_BOUNDS = {
    all: [[-52, -165], [70, 175]],
    europe: [[35, -12], [68, 34]],
    na: [[15, -135], [62, -55]],
    apac: [[-44, 92], [48, 158]],
    me: [[12, 24], [43, 64]],
    sa: [[-55, -82], [13, -34]],
  };

  // City coordinates (lowercase normalized city name -> [lat, lng])
  const CITY_COORDS = {
    'london': [51.5074, -0.1278],
    'manchester': [53.4808, -2.2426],
    'edinburgh': [55.9533, -3.1883],
    'glasgow': [55.8642, -4.2518],
    'frankfurt': [50.1109, 8.6821],
    'berlin': [52.52, 13.405],
    'munich': [48.1351, 11.582],
    'dusseldorf': [51.2277, 6.7735],
    'amsterdam': [52.3676, 4.9041],
    'rotterdam': [51.9244, 4.4777],
    'stockholm': [59.3293, 18.0686],
    'gothenburg': [57.7089, 11.9746],
    'malmo': [55.605, 13.0038],
    'oslo': [59.9139, 10.7522],
    'stavanger': [58.97, 5.7331],
    'helsinki': [60.1699, 24.9384],
    'copenhagen': [55.6761, 12.5683],
    'zurich': [47.3769, 8.5417],
    'geneva': [46.2044, 6.1432],
    'paris': [48.8566, 2.3522],
    'marseille': [43.2965, 5.3698],
    'madrid': [40.4168, -3.7038],
    'barcelona': [41.3874, 2.1686],
    'lisbon': [38.7223, -9.1393],
    'milan': [45.4642, 9.19],
    'rome': [41.9028, 12.4964],
    'palermo': [38.1157, 13.3615],
    'vienna': [48.2082, 16.3738],
    'brussels': [50.8503, 4.3517],
    'dublin': [53.3498, -6.2603],
    'warsaw': [52.2297, 21.0122],
    'prague': [50.0755, 14.4378],
    'budapest': [47.4979, 19.0402],
    'bucharest': [44.4268, 26.1025],
    'sofia': [42.6977, 23.3219],
    'athens': [37.9838, 23.7275],
    'istanbul': [41.0082, 28.9784],
    'ankara': [39.9334, 32.8597],
    'tallinn': [59.437, 24.7536],
    'riga': [56.9496, 24.1052],
    'vilnius': [54.6872, 25.2797],
    'kyiv': [50.4501, 30.5234],
    'belgrade': [44.7866, 20.4489],
    'zagreb': [45.815, 15.9819],
    'ljubljana': [46.0569, 14.5058],
    'bratislava': [48.1486, 17.1077],
    'reykjavik': [64.1466, -21.9426],
    'luxembourg': [49.6116, 6.1319],
    'new york': [40.7128, -74.006],
    'secaucus': [40.7895, -74.0565],
    'newark': [40.7357, -74.1724],
    'chicago': [41.8781, -87.6298],
    'dallas': [32.7767, -96.797],
    'atlanta': [33.749, -84.388],
    'miami': [25.7617, -80.1918],
    'seattle': [47.6062, -122.3321],
    'los angeles': [34.0522, -118.2437],
    'san jose': [37.3382, -121.8863],
    'san francisco': [37.7749, -122.4194],
    'phoenix': [33.4484, -112.074],
    'denver': [39.7392, -104.9903],
    'ashburn': [39.0438, -77.4874],
    'manassas': [38.7509, -77.4753],
    'buffalo': [42.8864, -78.8784],
    'boston': [42.3601, -71.0589],
    'houston': [29.7604, -95.3698],
    'salt lake city': [40.7608, -111.891],
    'toronto': [43.6532, -79.3832],
    'montreal': [45.5017, -73.5673],
    'vancouver': [49.2827, -123.1207],
    'mexico city': [19.4326, -99.1332],
    'sao paulo': [-23.5505, -46.6333],
    'buenos aires': [-34.6037, -58.3816],
    'santiago': [-33.4489, -70.6693],
    'bogota': [4.711, -74.0721],
    'lima': [-12.0464, -77.0428],
    'tokyo': [35.6762, 139.6503],
    'osaka': [34.6937, 135.5023],
    'singapore': [1.3521, 103.8198],
    'hong kong': [22.3193, 114.1694],
    'seoul': [37.5665, 126.978],
    'taipei': [25.033, 121.5654],
    'sydney': [-33.8688, 151.2093],
    'melbourne': [-37.8136, 144.9631],
    'perth': [-31.9505, 115.8605],
    'brisbane': [-27.4698, 153.0251],
    'auckland': [-36.8485, 174.7633],
    'mumbai': [19.076, 72.8777],
    'bangalore': [12.9716, 77.5946],
    'chennai': [13.0827, 80.2707],
    'delhi': [28.7041, 77.1025],
    'dubai': [25.2048, 55.2708],
    'tel aviv': [32.0853, 34.7818],
    'johannesburg': [-26.2041, 28.0473],
    'cape town': [-33.9249, 18.4241],
    'cairo': [30.0444, 31.2357],
    'bangkok': [13.7563, 100.5018],
    'kuala lumpur': [3.139, 101.6869],
    'jakarta': [-6.2088, 106.8456],
    'manila': [14.5995, 120.9842],
    'hanoi': [21.0278, 105.8342],
  };

  // Country ISO alpha-2 & normalized country name -> [lat, lng]
  const COUNTRY_COORDS = {
    'AD': [42.5063, 1.5218],
    'AE': [25.2048, 55.2708],
    'AL': [41.3275, 19.8187],
    'AM': [40.1792, 44.4991],
    'AR': [-34.6037, -58.3816],
    'AT': [48.2082, 16.3738],
    'AU': [-33.8688, 151.2093],
    'AZ': [40.4093, 49.8671],
    'BA': [43.8563, 18.4131],
    'BD': [23.8103, 90.4125],
    'BE': [50.8503, 4.3517],
    'BG': [42.6977, 23.3219],
    'BH': [26.2285, 50.586],
    'BO': [-16.4897, -68.1193],
    'BR': [-23.5505, -46.6333],
    'BS': [25.0343, -77.3963],
    'BT': [27.4728, 89.639],
    'CA': [43.6532, -79.3832],
    'CH': [47.3769, 8.5417],
    'CL': [-33.4489, -70.6693],
    'CO': [4.711, -74.0721],
    'CR': [9.9281, -84.0907],
    'CY': [35.1856, 33.3823],
    'CZ': [50.0755, 14.4378],
    'DE': [50.1109, 8.6821],
    'DK': [55.6761, 12.5683],
    'DO': [18.4861, -69.9312],
    'DZ': [36.7538, 3.0588],
    'EC': [-0.1807, -78.4678],
    'EE': [59.437, 24.7536],
    'EG': [30.0444, 31.2357],
    'ES': [40.4168, -3.7038],
    'FI': [60.1699, 24.9384],
    'FR': [48.8566, 2.3522],
    'GB': [51.5074, -0.1278],
    'UK': [51.5074, -0.1278],
    'GE': [41.7151, 44.8271],
    'GH': [5.6037, -0.187],
    'GR': [37.9838, 23.7275],
    'GT': [14.6349, -90.5069],
    'HK': [22.3193, 114.1694],
    'HR': [45.815, 15.9819],
    'HU': [47.4979, 19.0402],
    'ID': [-6.2088, 106.8456],
    'IE': [53.3498, -6.2603],
    'IL': [32.0853, 34.7818],
    'IM': [54.1509, -4.4821],
    'IN': [19.076, 72.8777],
    'IQ': [33.3152, 44.3661],
    'IR': [35.6892, 51.389],
    'IS': [64.1466, -21.9426],
    'IT': [45.4642, 9.19],
    'JM': [17.9712, -76.7936],
    'JO': [31.9454, 35.9284],
    'JP': [35.6762, 139.6503],
    'KE': [-1.2921, 36.8219],
    'KH': [11.5564, 104.9282],
    'KR': [37.5665, 126.978],
    'KW': [29.3759, 47.9774],
    'KZ': [51.1694, 71.4491],
    'LA': [17.9757, 102.6331],
    'LB': [33.8938, 35.5018],
    'LI': [47.141, 9.5209],
    'LK': [6.9271, 79.8612],
    'LT': [54.6872, 25.2797],
    'LU': [49.6116, 6.1319],
    'LV': [56.9496, 24.1052],
    'MA': [33.5731, -7.5898],
    'MC': [43.7384, 7.4246],
    'MD': [47.0105, 28.8638],
    'ME': [42.4304, 19.2594],
    'MK': [41.9973, 21.428],
    'MM': [16.8409, 96.1735],
    'MN': [47.8864, 106.9057],
    'MO': [22.1987, 113.5439],
    'MT': [35.8989, 14.5146],
    'MX': [19.4326, -99.1332],
    'MY': [3.139, 101.6869],
    'NG': [6.5244, 3.3792],
    'NL': [52.3676, 4.9041],
    'NO': [59.9139, 10.7522],
    'NP': [27.7172, 85.324],
    'NZ': [-36.8485, 174.7633],
    'PA': [8.9824, -79.5199],
    'PE': [-12.0464, -77.0428],
    'PH': [14.5995, 120.9842],
    'PK': [24.8607, 67.0011],
    'PL': [52.2297, 21.0122],
    'PR': [18.4655, -66.1057],
    'PT': [38.7223, -9.1393],
    'PY': [-25.2637, -57.5759],
    'QA': [25.2854, 51.531],
    'RO': [44.4268, 26.1025],
    'RS': [44.7866, 20.4489],
    'RU': [55.7558, 37.6173],
    'SA': [24.7136, 46.6753],
    'SE': [59.3293, 18.0686],
    'SG': [1.3521, 103.8198],
    'SI': [46.0569, 14.5058],
    'SK': [48.1486, 17.1077],
    'SN': [14.7167, -17.4677],
    'TH': [13.7563, 100.5018],
    'TN': [36.8065, 10.1815],
    'TR': [41.0082, 28.9784],
    'TW': [25.033, 121.5654],
    'UA': [50.4501, 30.5234],
    'US': [39.0438, -95.6752],
    'UY': [-34.9011, -56.1645],
    'UZ': [41.2995, 69.2401],
    'VE': [10.4806, -66.9036],
    'VN': [21.0278, 105.8342],
    'ZA': [-26.2041, 28.0473],
  };

  const COUNTRY_NAME_TO_CODE = {
    'united states': 'US', 'usa': 'US',
    'united kingdom': 'GB', 'uk': 'GB', 'britain': 'GB', 'britain (uk)': 'GB',
    'germany': 'DE', 'sweden': 'SE', 'netherlands': 'NL', 'the netherlands': 'NL',
    'france': 'FR', 'switzerland': 'CH', 'canada': 'CA', 'japan': 'JP',
    'singapore': 'SG', 'australia': 'AU', 'norway': 'NO', 'finland': 'FI',
    'denmark': 'DK', 'poland': 'PL', 'spain': 'ES', 'italy': 'IT',
    'austria': 'AT', 'belgium': 'BE', 'ireland': 'IE', 'czech republic': 'CZ',
    'czechia': 'CZ', 'romania': 'RO', 'hungary': 'HU', 'bulgaria': 'BG',
    'turkey': 'TR', 'turkiye': 'TR', 'brazil': 'BR', 'argentina': 'AR',
    'mexico': 'MX', 'india': 'IN', 'south korea': 'KR', 'korea (south)': 'KR',
    'hong kong': 'HK', 'taiwan': 'TW', 'new zealand': 'NZ', 'south africa': 'ZA',
    'united arab emirates': 'AE', 'israel': 'IL', 'ukraine': 'UA', 'portugal': 'PT',
    'greece': 'GR', 'serbia': 'RS', 'croatia': 'HR', 'slovenia': 'SI',
    'slovakia': 'SK', 'estonia': 'EE', 'latvia': 'LV', 'lithuania': 'LT',
    'iceland': 'IS', 'luxembourg': 'LU', 'albania': 'AL', 'moldova': 'MD',
    'chile': 'CL', 'colombia': 'CO', 'peru': 'PE', 'malaysia': 'MY',
    'thailand': 'TH', 'indonesia': 'ID', 'philippines': 'PH', 'vietnam': 'VN',
  };

  function resolveCoordinates(server) {
    if (!server) return null;
    if (typeof server.latitude === 'number' && typeof server.longitude === 'number' &&
        (server.latitude !== 0 || server.longitude !== 0)) {
      return [server.latitude, server.longitude];
    }

    const cityKey = String(server.city || '').trim().toLowerCase();
    if (cityKey && CITY_COORDS[cityKey]) {
      return CITY_COORDS[cityKey];
    }

    let code = String(server.country_code || '').trim().toUpperCase();
    if (code.length > 2) {
      code = COUNTRY_NAME_TO_CODE[code.toLowerCase()] || '';
    }
    if (code && COUNTRY_COORDS[code]) {
      return COUNTRY_COORDS[code];
    }

    const countryName = String(server.country || '').trim().toLowerCase();
    const mapped = COUNTRY_NAME_TO_CODE[countryName];
    if (mapped && COUNTRY_COORDS[mapped]) {
      return COUNTRY_COORDS[mapped];
    }

    // Infer country code from common hostname prefixes (e.g., de1023.nordvpn.com, se-sto-wg-001)
    const host = String(server.hostname || '').toLowerCase();
    const prefixMatch = host.match(/^([a-z]{2})[\d\-]/);
    if (prefixMatch) {
      const pCode = prefixMatch[1].toUpperCase();
      if (COUNTRY_COORDS[pCode]) return COUNTRY_COORDS[pCode];
    }

    return null;
  }

  function resolveCountryCode(server) {
    if (!server) return '';
    let code = String(server.country_code || '').trim().toUpperCase();
    if (code.length === 2) return code;
    const countryName = String(server.country || '').trim().toLowerCase();
    if (COUNTRY_NAME_TO_CODE[countryName]) return COUNTRY_NAME_TO_CODE[countryName];
    if (code && COUNTRY_NAME_TO_CODE[code.toLowerCase()]) return COUNTRY_NAME_TO_CODE[code.toLowerCase()];
    return code.slice(0, 2);
  }

  function clusterServers(servers, resultsByHost) {
    const groups = new Map();

    for (const srv of servers) {
      const coords = resolveCoordinates(srv);
      if (!coords) continue;

      const code = resolveCountryCode(srv) || 'UN';
      const cityLabel = (srv.city && srv.city !== srv.country) ? srv.city : (srv.country || code);
      // Snap key to city+country or rounded lat/lng so identical places merge cleanly
      const key = `${code}:${cityLabel.toLowerCase()}:${coords[0].toFixed(1)},${coords[1].toFixed(1)}`;

      let grp = groups.get(key);
      if (!grp) {
        grp = {
          key,
          lat: coords[0],
          lng: coords[1],
          city: cityLabel,
          country: srv.country || code,
          countryCode: code,
          servers: [],
          totalLoad: 0,
          realCount: 0,
          p1Count: 0,
          silentCount: 0,
          bestPing: null,
        };
        groups.set(key, grp);
      }

      grp.servers.push(srv);
      grp.totalLoad += Number(srv.load || 0);

      const res = resultsByHost.get(srv.hostname) || resultsByHost.get(srv.id);
      if (res) {
        if (res.verdict === 'REAL' || res.verdict === 'FRESH') {
          grp.realCount++;
          if (res.ping_ms > 0 && (grp.bestPing === null || res.ping_ms < grp.bestPing)) {
            grp.bestPing = res.ping_ms;
          }
        } else if (res.verdict === 'P1') {
          grp.p1Count++;
        } else if (res.verdict === 'SILENT') {
          grp.silentCount++;
        }
      }
    }

    const clusters = Array.from(groups.values()).map(g => {
      let status = 'untested';
      if (g.realCount > 0) status = 'real';
      else if (g.p1Count > 0) status = 'p1';
      else if (g.silentCount > 0) status = 'silent';

      return {
        ...g,
        avgLoad: g.servers.length ? Math.round(g.totalLoad / g.servers.length) : 0,
        status,
      };
    });

    // Render larger or audited clusters cleanly
    clusters.sort((a, b) => a.servers.length - b.servers.length);
    return clusters;
  }

  return {
    REGION_BOUNDS,
    resolveCoordinates,
    resolveCountryCode,
    clusterServers,
    COUNTRY_NAME_TO_CODE,
  };
})();
